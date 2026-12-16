//go:build integration

package moha

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/mosquitto"

	"moha/internal/broker"
)

func TestMQTTIntegration(t *testing.T) {
	brokerURL := integrationBroker(t, "MOHA_TEST_MQTT_URL")
	id := "moha-it-" + strings.ToLower(rand.Text()[:12])
	robotID := strconv.FormatInt(time.Now().UnixNano(), 10)

	ha := eventTestClient(t, brokerURL, "ha-legacy")
	buttonTopic := findRobotCommandTopic(robotID)
	waitMQTTToken(t, ha.Publish(buttonTopic, 1, true, findRobotPress)) // stale before Moha connects
	t.Cleanup(func() { waitMQTTToken(t, ha.Publish(buttonTopic, 1, true, "")) })
	legacyTopic := "homeassistant/binary_sensor/" + id + "_connectivity/config"
	legacy := make(chan mqtt.Message, 2)
	waitMQTTToken(t, ha.Publish(legacyTopic, 1, true, `{"name":"Connectivity"}`))
	waitMQTTToken(t, ha.Subscribe(legacyTopic, 1, func(_ mqtt.Client, msg mqtt.Message) { legacy <- msg }))
	if msg := awaitEvent(t, legacy); !msg.Retained() || len(msg.Payload()) == 0 {
		t.Fatal("expected a retained legacy discovery config")
	}
	path := filepath.Join(t.TempDir(), "config.json")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	baseURL := "http://" + listener.Addr().String()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	var serveErr error
	go func() {
		defer close(done)
		serveErr = serveHTTPAndMQTT(ctx, func(context.Context) (net.Listener, error) {
			return listener, nil
		}, config{}, serviceOptions{}, path, id)
	}()
	stop := sync.OnceFunc(func() {
		cancel()
		select {
		case <-done:
			if serveErr != nil {
				t.Errorf("server error: %v", serveErr)
			}
		case <-time.After(12 * time.Second):
			t.Error("server did not stop")
		}
	})
	t.Cleanup(stop)

	httpClient := &http.Client{
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	t.Cleanup(httpClient.CloseIdleConnections)
	resp, err := httpClient.PostForm(baseURL+"/setup", url.Values{"mqtt_url": {brokerURL}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("setup returned %s, want redirect to /", resp.Status)
	}
	if saved, err := loadConfig(path, config{}); err != nil || saved.MQTTURL != brokerURL || saved.RobotID != "" {
		t.Fatal("setup did not persist the broker URL")
	}

	waitForOnlinePage(t, httpClient, baseURL)
	if msg := awaitEvent(t, legacy); len(msg.Payload()) != 0 {
		t.Fatalf("expected legacy discovery removal, got %q", msg.Payload())
	}
	checkMOVAPublications(t, brokerURL, robotID)
	checkAdditionalRobots(t, brokerURL)
	t.Run("simulated fleet", func(t *testing.T) { checkSimulatedFleet(t, brokerURL) })
	checkAvailability(t, brokerURL, id, "online")
	stop()
	checkAvailability(t, brokerURL, id, "offline")
	checkKnownRobotAfterRestart(t, brokerURL, id, path+".devices.json", robotID)
}

func TestValetudoOverlaysIntegration(t *testing.T) {
	brokerURL := integrationBroker(t, "MOHA_TEST_MQTT_URL")
	bridgeID := "map-it-" + strings.ToLower(rand.Text()[:12])
	robotID := strconv.FormatInt(time.Now().UnixNano(), 10)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, robotID), 0700); err != nil {
		t.Fatal(err)
	}
	blob := frameFixture(t, 9, 3, 3, bytes.Repeat([]byte{1}, 9), `{"vw":{"rect":[[0,0,50,50]]}}`)
	if err := os.WriteFile(filepath.Join(dir, robotID, "9"), []byte(`{"mapstr":[{"map":"`+blob+`"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	observer := eventTestClient(t, brokerURL, "map-observer")
	availability := make(chan mqtt.Message, 2)
	batteries := make(chan mqtt.Message, 2)
	frames := make(chan mqtt.Message, 2)
	for topic, events := range map[string]chan mqtt.Message{
		"moha/" + bridgeID + "/availability":                   availability,
		"moha-map/" + robotID + "/BatteryStateAttribute/level": batteries,
		"moha-map/" + robotID + "/MapData/map-data":            frames,
	} {
		waitMQTTToken(t, observer.Subscribe(topic, 1, func(_ mqtt.Client, msg mqtt.Message) { events <- msg }))
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runMQTT(ctx, config{MQTTURL: brokerURL}, serviceOptions{savedMapDir: dir, valetudoMap: true}, bridgeID, filepath.Join(dir, "devices.json"), &atomic.Bool{})
	}()
	t.Cleanup(func() { cancel(); <-done })
	if got := string(awaitEvent(t, availability).Payload()); got != "online" {
		t.Fatalf("bridge availability: %q", got)
	}
	connectFakeRobot(t, brokerURL, fakeV50(robotID))
	if got := string(awaitEvent(t, batteries).Payload()); got != "82" {
		t.Fatalf("camera battery: %q", got)
	}
	z, err := zlib.NewReader(bytes.NewReader(awaitEvent(t, frames).Payload()))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var frame struct{ Entities []struct{ Type string } }
	if err := json.NewDecoder(z).Decode(&frame); err != nil {
		t.Fatal(err)
	}
	if len(frame.Entities) != 1 || frame.Entities[0].Type != "no_go_area" {
		t.Fatalf("camera did not receive the saved no-go zone: %+v", frame.Entities)
	}
}

func TestPropertiesCLIIntegration(t *testing.T) {
	brokerURL := integrationBroker(t, "MOHA_TEST_MQTT_URL")
	t.Setenv("MQTT_URL", brokerURL)
	robotID := strconv.FormatInt(time.Now().UnixNano(), 10)
	robot := eventTestClient(t, brokerURL, "robot")
	commands := make(chan mqtt.Message, 1)
	waitMQTTToken(t, robot.Subscribe("/ctrl/"+robotID+"/", 1, func(_ mqtt.Client, msg mqtt.Message) { commands <- msg }))

	done := make(chan error, 1)
	var stdout bytes.Buffer
	go func() {
		done <- RunCLI(t.Context(), []string{"--device", robotID, "get", "3.1"}, &stdout, io.Discard)
	}()
	msg := awaitEvent(t, commands)
	var req movaEnvelope[[]propertyRequest]
	if err := json.Unmarshal(msg.Payload(), &req); err != nil {
		t.Fatal(err)
	}
	if msg.Retained() || req.RobotID != robotID || req.ID == 0 || req.MID == 0 || req.Method != "get_properties" || req.From != "userIot" ||
		len(req.Params) != 1 || req.Params[0] != (propertyRequest{robotID, propertyKey{3, 1}}) {
		t.Fatalf("unexpected properties request: %s", msg.Payload())
	}
	topic := "/recv/" + robotID + "/uid/model/eu/"
	for _, reply := range []struct{ id, value int }{{req.ID + 1, 0}, {req.ID, 87}} {
		payload := fmt.Sprintf(`{"id":%d,"data":{"result":[{"siid":3,"piid":1,"value":%d,"code":0}]}}`, reply.id, reply.value)
		waitMQTTToken(t, robot.Publish(topic, 1, false, payload))
	}
	if err := awaitEvent(t, done); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), `"value": 87`) {
		t.Fatalf("unexpected output: %s", stdout.String())
	}
}

func TestActionsCLIIntegration(t *testing.T) {
	brokerURL := integrationBroker(t, "MOHA_TEST_MQTT_URL")
	t.Setenv("MQTT_URL", brokerURL)
	robotID := strconv.FormatInt(time.Now().UnixNano(), 10)
	robot := eventTestClient(t, brokerURL, "robot")
	commands := make(chan mqtt.Message, 1)
	waitMQTTToken(t, robot.Subscribe("/ctrl/"+robotID+"/", 1, func(_ mqtt.Client, msg mqtt.Message) { commands <- msg }))

	for _, tc := range []struct {
		name       string
		siid, aiid uint16
		code       int
	}{
		{"play-test-sound", 7, 2, 0},
		{"play-test-sound", 7, 2, -1},
		{"find-robot", 7, 1, 0},
		{"request-map", 6, 1, 0},
		{"request-saved-map", 6, 1, 0},
	} {
		t.Run(fmt.Sprintf("%s/%d", tc.name, tc.code), func(t *testing.T) {
			done := make(chan error, 1)
			var stdout bytes.Buffer
			go func() {
				done <- RunCLI(t.Context(), []string{"--device", robotID, "action", tc.name}, &stdout, io.Discard)
			}()
			msg := awaitEvent(t, commands)
			var req movaEnvelope[struct {
				actionRequest
				In json.RawMessage `json:"in"`
			}]
			if err := json.Unmarshal(msg.Payload(), &req); err != nil {
				t.Fatal(err)
			}
			if msg.Retained() || req.RobotID != robotID || req.ID == 0 || req.MID == 0 || req.Method != "action" || req.From != "userIot" ||
				req.Params.RobotID != robotID || req.Params.SIID != tc.siid || req.Params.AIID != tc.aiid {
				t.Fatalf("unexpected %s request: %s", tc.name, msg.Payload())
			}
			if tc.siid == 6 {
				wantInput := `{"req_type":1,"frame_type":"I","force_type":1}`
				if tc.name == "request-saved-map" {
					wantInput = `{"frame_type":"T"}`
				}
				var in []struct {
					PIID  uint16 `json:"piid"`
					Value string `json:"value"`
				}
				if err := json.Unmarshal(req.Params.In, &in); err != nil || len(in) != 1 || in[0].PIID != 2 || in[0].Value != wantInput {
					t.Fatalf("unexpected map input: %s", req.Params.In)
				}
			} else if req.Params.In != nil {
				t.Fatalf("unexpected audio input: %s", req.Params.In)
			}
			out := ""
			if tc.name == "request-map" {
				out = `,"out":[{"piid":3,"value":"ali_dreame//123/0"}]`
			}
			payload := fmt.Sprintf(`{"id":%d,"data":{"result":{"siid":%d,"aiid":%d,"code":%d%s}}}`, req.ID, tc.siid, tc.aiid, tc.code, out)
			waitMQTTToken(t, robot.Publish("/recv/"+robotID+"/uid/model/eu/", 1, false, payload))
			if err := awaitEvent(t, done); (err != nil) != (tc.code != 0) {
				t.Fatalf("code %d: unexpected error: %v", tc.code, err)
			}
			if !strings.Contains(stdout.String(), fmt.Sprintf(`"code": %d`, tc.code)) {
				t.Fatalf("unexpected output: %s", stdout.String())
			}
		})
	}
}

func checkMOVAPublications(t *testing.T, brokerURL, robotID string) {
	t.Helper()
	robot := eventTestClient(t, brokerURL, "robot")
	observer := eventTestClient(t, brokerURL, "ha")
	resultTopic := "/result/" + robotID + "/"
	replies := make(chan mqtt.Message, 1)
	commands := make(chan mqtt.Message, 4)
	waitMQTTToken(t, robot.Subscribe(resultTopic, 1, func(_ mqtt.Client, msg mqtt.Message) { replies <- msg }))
	waitMQTTToken(t, robot.Subscribe("/ctrl/"+robotID+"/", 1, func(_ mqtt.Client, msg mqtt.Message) { commands <- msg }))
	buttonTopic := findRobotCommandTopic(robotID)
	const firmware = "4.3.9_4676"
	const model = "mova.vacuum.r2582a"
	waitMQTTToken(t, robot.Publish("/pair/"+robotID+"/uid/"+model+"/", 2, false,
		`{"id":0,"did":`+robotID+`,"data":{"method":"dev_start","params":{"ver":"`+firmware+`"}}}`))
	if reply := awaitEvent(t, replies); string(reply.Payload()) != `{"id":0}` || reply.Retained() {
		t.Fatalf("unexpected dev_start reply: %q, retained: %v", reply.Payload(), reply.Retained())
	}

	batteryTopic := "moha/mova/" + robotID + "/battery"
	battery := make(chan mqtt.Message, 1)
	waitMQTTToken(t, observer.Subscribe(batteryTopic, 1, func(_ mqtt.Client, msg mqtt.Message) { battery <- msg }))
	waitMQTTToken(t, robot.Publish("/status/"+robotID+"/uid/"+model+"/eu/", 1, false,
		`{"data":{"method":"properties_changed","params":[{"siid":2,"piid":1,"value":6},{"siid":3,"piid":1,"value":87}]}}`))
	if update := awaitEvent(t, battery); string(update.Payload()) != "87" {
		t.Fatalf("unexpected battery update: %q", update.Payload())
	}
	dockTopic := robotStateTopic(robotID, "dock_status")
	dock := make(chan mqtt.Message, 1)
	waitMQTTToken(t, observer.Subscribe(dockTopic, 1, func(_ mqtt.Client, msg mqtt.Message) { dock <- msg }))
	replyToInitialVacuumRead(t, robot, commands, robotID)
	if msg := awaitEvent(t, dock); string(msg.Payload()) != "idle" {
		t.Fatalf("unexpected initial dock status: %q", msg.Payload())
	}

	late := eventTestClient(t, brokerURL, "late")
	base := "homeassistant/sensor/moha_mova_" + robotID
	discoveryTopic, firmwareConfig := base+"/battery/config", base+"/firmware/config"
	firmwareTopic := "moha/mova/" + robotID + "/firmware"
	vacuumConfig := "homeassistant/vacuum/moha_mova_" + robotID + "/vacuum/config"
	vacuumTopic := "moha/mova/" + robotID + "/vacuum"
	buttonConfig := "homeassistant/button/moha_mova_" + robotID + "/find_robot/config"
	initialTopics := map[string]string{
		robotStateTopic(robotID, "fault_code"):       "0",
		robotStateTopic(robotID, "charging_status"):  "charging",
		robotStateTopic(robotID, "task_status_code"): "0",
		robotStateTopic(robotID, "dock_status"):      "idle",
		robotStateTopic(robotID, "cleaning_time"):    "17",
	}
	pending := map[string]byte{discoveryTopic: 1, batteryTopic: 1, firmwareConfig: 1, firmwareTopic: 1, vacuumConfig: 1, vacuumTopic: 1, buttonConfig: 1}
	for topic := range initialTopics {
		pending[topic] = 1
	}
	faultConfig := base + "/fault_code/config"
	pending[faultConfig] = 1
	messages := make(chan mqtt.Message, len(pending)+2)
	waitMQTTToken(t, late.SubscribeMultiple(pending, func(_ mqtt.Client, msg mqtt.Message) { messages <- msg }))
	for len(pending) > 0 {
		msg := awaitEvent(t, messages)
		if !msg.Retained() {
			t.Fatalf("expected retained message on %s", msg.Topic())
		}
		switch msg.Topic() {
		case discoveryTopic:
			var payload struct {
				Class string `json:"device_class"`
				Topic string `json:"state_topic"`
			}
			if err := json.Unmarshal(msg.Payload(), &payload); err != nil || payload.Class != "battery" || payload.Topic != batteryTopic {
				t.Fatalf("unexpected battery discovery: %s (%v)", msg.Payload(), err)
			}
		case batteryTopic:
			if string(msg.Payload()) != "87" {
				t.Fatalf("unexpected retained battery: %q", msg.Payload())
			}
		case firmwareConfig:
			var payload struct {
				Topic string `json:"state_topic"`
			}
			if err := json.Unmarshal(msg.Payload(), &payload); err != nil || payload.Topic != firmwareTopic {
				t.Fatalf("unexpected firmware discovery: %s (%v)", msg.Payload(), err)
			}
		case vacuumConfig:
			var payload struct {
				StateTopic   string   `json:"state_topic"`
				CommandTopic string   `json:"command_topic"`
				Features     []string `json:"supported_features"`
			}
			if err := json.Unmarshal(msg.Payload(), &payload); err != nil || payload.StateTopic != vacuumTopic ||
				payload.CommandTopic != vacuumCommandTopic(robotID) || !slices.Equal(payload.Features, []string{"start", "pause", "stop", "return_home", "locate", "status", "fan_speed", "send_command", "clean_spot"}) {
				t.Fatalf("unexpected vacuum discovery: %s (%v)", msg.Payload(), err)
			}
		case buttonConfig:
			var payload struct {
				Name         string `json:"name"`
				CommandTopic string `json:"command_topic"`
				PayloadPress string `json:"payload_press"`
				StateTopic   string `json:"state_topic"`
				Retain       *bool  `json:"retain"`
			}
			if err := json.Unmarshal(msg.Payload(), &payload); err != nil || payload.Name != "Find Robot" ||
				payload.CommandTopic != buttonTopic || payload.PayloadPress != "PRESS" || payload.StateTopic != "" ||
				payload.Retain == nil || *payload.Retain {
				t.Fatalf("unexpected Find Robot discovery: %s (%v)", msg.Payload(), err)
			}
		case vacuumTopic:
			if string(msg.Payload()) != `{"state":"docked","segments":{}}` {
				t.Fatalf("unexpected retained vacuum state: %q", msg.Payload())
			}
		case firmwareTopic:
			if string(msg.Payload()) != firmware {
				t.Fatalf("unexpected retained firmware: %q", msg.Payload())
			}
		case faultConfig:
			if !strings.Contains(string(msg.Payload()), `"state_topic":"`+robotStateTopic(robotID, "fault_code")+`"`) {
				t.Fatalf("unexpected fault sensor discovery: %s", msg.Payload())
			}
		default:
			if want, ok := initialTopics[msg.Topic()]; !ok || string(msg.Payload()) != want {
				t.Fatalf("unexpected initial property on %s: %q", msg.Topic(), msg.Payload())
			}
		}
		delete(pending, msg.Topic())
	}

	waitMQTTToken(t, observer.Publish(buttonTopic, 1, false, "not-a-press"))
	select {
	case msg := <-commands:
		t.Fatalf("unexpected action from retained or invalid press: %s", msg.Payload())
	case <-time.After(200 * time.Millisecond):
	}
	waitMQTTToken(t, observer.Publish(buttonTopic, 1, false, "PRESS"))
	msg := awaitEvent(t, commands)
	var req movaEnvelope[struct {
		actionRequest
		In json.RawMessage `json:"in"`
	}]
	if err := json.Unmarshal(msg.Payload(), &req); err != nil || msg.Retained() || req.Method != "action" || req.ID == 0 ||
		req.Params.RobotID != robotID || req.Params.SIID != 7 || req.Params.AIID != 1 || req.Params.In != nil {
		t.Fatalf("unexpected Find Robot action: %s (%v)", msg.Payload(), err)
	}
	// Live state still reaches HA while the locator is waiting for its reply.
	waitMQTTToken(t, robot.Publish("/status/"+robotID+"/uid/"+model+"/eu/", 1, false,
		`{"data":{"method":"properties_changed","params":[{"siid":3,"piid":1,"value":86}]}}`))
	if update := awaitEvent(t, battery); string(update.Payload()) != "86" {
		t.Fatalf("unexpected battery update while Find Robot was pending: %q", update.Payload())
	}
	waitMQTTToken(t, robot.Publish("/recv/"+robotID+"/uid/model/eu/", 1, false,
		fmt.Sprintf(`{"id":%d,"data":{"result":{"siid":7,"aiid":1,"code":0}}}`, req.ID)))

	volume := make(chan mqtt.Message, 2)
	waitMQTTToken(t, observer.Subscribe(robotStateTopic(robotID, "volume"), 1, func(_ mqtt.Client, msg mqtt.Message) { volume <- msg }))
	waitMQTTToken(t, observer.Publish(volumeCommandTopic(robotID), 1, false, "67"))
	for _, method := range []string{"set_properties", "get_properties"} {
		msg := awaitEvent(t, commands)
		var cmd movaEnvelope[[]struct {
			propertyRequest
			Value *int `json:"value"`
		}]
		if err := json.Unmarshal(msg.Payload(), &cmd); err != nil || cmd.Method != method || len(cmd.Params) != 1 || cmd.Params[0].propertyRequest != (propertyRequest{robotID, propertyKey{7, 1}}) {
			t.Fatalf("unexpected volume command: %s", msg.Payload())
		}
		reply := `{"siid":7,"piid":1,"code":0}`
		if method == "set_properties" {
			if cmd.Params[0].Value == nil || *cmd.Params[0].Value != 67 {
				t.Fatal("wrong volume")
			}
		} else {
			reply = `{"siid":7,"piid":1,"code":0,"value":66}`
		}
		waitMQTTToken(t, robot.Publish("/recv/"+robotID+"/uid/"+model+"/eu/", 1, false, fmt.Sprintf(`{"id":%d,"data":{"result":[%s]}}`, cmd.ID, reply)))
	}
	if msg := awaitEvent(t, volume); string(msg.Payload()) != "66" {
		t.Fatalf("expected confirmed volume, got %s", msg.Payload())
	}

	childLock := make(chan mqtt.Message, 1)
	waitMQTTToken(t, observer.Subscribe(robotStateTopic(robotID, "child_lock"), 1, func(_ mqtt.Client, msg mqtt.Message) { childLock <- msg }))
	waitMQTTToken(t, observer.Publish(robotStateTopic(robotID, "settings/child_lock/set"), 1, false, "ON"))
	for _, tc := range []struct{ method, reply string }{
		{"get_properties", `[{"siid":4,"piid":27,"code":0,"value":false},{"siid":4,"piid":7,"code":0,"value":0}]`},
		{"set_properties", `[{"siid":4,"piid":27,"code":0}]`},
		{"get_properties", `[{"siid":4,"piid":27,"code":0,"value":true}]`},
	} {
		msg := awaitEvent(t, commands)
		var cmd movaEnvelope[[]struct {
			propertyRequest
			Value *bool `json:"value"`
		}]
		if err := json.Unmarshal(msg.Payload(), &cmd); err != nil || cmd.Method != tc.method || len(cmd.Params) == 0 || cmd.Params[0].propertyRequest != (propertyRequest{robotID, propertyKey{4, 27}}) {
			t.Fatalf("unexpected app setting command: %s (%v)", msg.Payload(), err)
		}
		if tc.method == "set_properties" && (len(cmd.Params) != 1 || cmd.Params[0].Value == nil || !*cmd.Params[0].Value) {
			t.Fatal("expected the new child-lock value in its actual wire type")
		}
		waitMQTTToken(t, robot.Publish("/recv/"+robotID+"/uid/"+model+"/eu/", 1, false, fmt.Sprintf(`{"id":%d,"data":{"result":%s}}`, cmd.ID, tc.reply)))
	}
	if msg := awaitEvent(t, childLock); string(msg.Payload()) != "ON" {
		t.Fatalf("expected confirmed child lock, got %s", msg.Payload())
	}

	mode := make(chan mqtt.Message, 1)
	waitMQTTToken(t, observer.Subscribe(robotStateTopic(robotID, "cleaning_mode"), 1, func(_ mqtt.Client, msg mqtt.Message) { mode <- msg }))
	waitMQTTToken(t, observer.Publish(robotStateTopic(robotID, "cleaning_mode/set"), 1, false, "Mop"))
	for _, tc := range []struct{ method, reply string }{
		{"get_properties", `[{"siid":4,"piid":23,"code":0,"value":66050},{"siid":4,"piid":7,"code":0,"value":0},{"siid":4,"piid":26,"code":0,"value":false},{"siid":4,"piid":50,"code":0,"value":"[{\"k\":\"SmartHost\",\"v\":0}]"}]`},
		{"set_properties", `[{"siid":4,"piid":23,"code":0}]`},
		{"get_properties", `[{"siid":4,"piid":23,"code":0,"value":66049}]`},
	} {
		msg := awaitEvent(t, commands)
		var cmd movaEnvelope[[]struct {
			propertyRequest
			Value *int64 `json:"value"`
		}]
		if err := json.Unmarshal(msg.Payload(), &cmd); err != nil || cmd.Method != tc.method || len(cmd.Params) == 0 || cmd.Params[0].propertyRequest != (propertyRequest{robotID, propertyKey{4, 23}}) {
			t.Fatalf("unexpected cleaning-mode command: %s (%v)", msg.Payload(), err)
		}
		if tc.method == "set_properties" && (len(cmd.Params) != 1 || cmd.Params[0].Value == nil || *cmd.Params[0].Value != 66049) {
			t.Fatal("the mode write did not preserve the other setting bits")
		}
		waitMQTTToken(t, robot.Publish("/recv/"+robotID+"/uid/"+model+"/eu/", 1, false, fmt.Sprintf(`{"id":%d,"data":{"result":%s}}`, cmd.ID, tc.reply)))
	}
	if msg := awaitEvent(t, mode); string(msg.Payload()) != "Mop" {
		t.Fatalf("expected confirmed mode, got %s", msg.Payload())
	}

	suction := make(chan mqtt.Message, 2)
	waitMQTTToken(t, observer.Subscribe(robotStateTopic(robotID, "suction_code"), 1, func(_ mqtt.Client, msg mqtt.Message) { suction <- msg }))
	waitMQTTToken(t, observer.Publish(robotStateTopic(robotID, "vacuum/fan_speed/set"), 1, false, "turbo"))
	for _, method := range []string{"set_properties", "get_properties"} {
		msg := awaitEvent(t, commands)
		var cmd movaEnvelope[[]struct {
			propertyRequest
			Value *int `json:"value"`
		}]
		if err := json.Unmarshal(msg.Payload(), &cmd); err != nil || cmd.Method != method || len(cmd.Params) != 1 || cmd.Params[0].propertyRequest != (propertyRequest{robotID, propertyKey{4, 4}}) {
			t.Fatalf("unexpected suction command: %s (%v)", msg.Payload(), err)
		}
		reply := `{"siid":4,"piid":4,"code":0,"value":2}`
		if method == "set_properties" {
			if cmd.Params[0].Value == nil || *cmd.Params[0].Value != 3 {
				t.Fatal("wrong requested fan level")
			}
			reply = `{"siid":4,"piid":4,"code":0}`
		}
		waitMQTTToken(t, robot.Publish("/recv/"+robotID+"/uid/"+model+"/eu/", 1, false, fmt.Sprintf(`{"id":%d,"data":{"result":[%s]}}`, cmd.ID, reply)))
	}
	if msg := awaitEvent(t, suction); string(msg.Payload()) != "2" {
		t.Fatalf("expected confirmed fan level, got %s", msg.Payload())
	}

	for _, tc := range []struct {
		commandName string
		siid, aiid  uint16
	}{
		{"start", 2, 1}, {"pause", 2, 2}, {"stop", 4, 2}, {"return_to_base", 3, 1},
	} {
		waitMQTTToken(t, observer.Publish(vacuumCommandTopic(robotID), 1, false, tc.commandName))
		msg := awaitEvent(t, commands)
		var cmd movaEnvelope[actionRequest]
		if err := json.Unmarshal(msg.Payload(), &cmd); err != nil || cmd.Method != "action" ||
			cmd.Params.RobotID != robotID || cmd.Params.SIID != tc.siid || cmd.Params.AIID != tc.aiid || len(cmd.Params.In) != 0 {
			t.Fatalf("unexpected vacuum command: %s (%v)", msg.Payload(), err)
		}
		waitMQTTToken(t, robot.Publish("/recv/"+robotID+"/uid/"+model+"/eu/", 1, false,
			fmt.Sprintf(`{"id":%d,"data":{"result":{"siid":%d,"aiid":%d,"code":0}}}`, cmd.ID, tc.siid, tc.aiid)))
		// A subsequent Start could be discarded while the completion is in
		// flight; these commands are Start followed by Pause, Stop and Dock.
	}
}

func checkAdditionalRobots(t *testing.T, brokerURL string) {
	t.Helper()
	client := eventTestClient(t, brokerURL, "more-robots")
	stamp := time.Now().UnixNano()
	vacuum, mower := strconv.FormatInt(stamp, 10), strconv.FormatInt(stamp+1, 10)
	vacuumConfig := "homeassistant/button/moha_mova_" + vacuum + "/find_robot/config"
	mowerBase := "moha_mova_" + mower
	mowerConfig := "homeassistant/sensor/" + mowerBase + "/firmware/config"
	batteryTopic := robotStateTopic(vacuum, "battery")
	vacuumCtrl, mowerCtrl := "/ctrl/"+vacuum+"/", "/ctrl/"+mower+"/"
	vacuumResult := "/result/" + vacuum + "/"
	messages := make(chan mqtt.Message, 8)
	waitMQTTToken(t, client.SubscribeMultiple(map[string]byte{
		vacuumConfig: 1, "homeassistant/+/" + mowerBase + "/+/config": 1,
		batteryTopic: 1, vacuumCtrl: 1, mowerCtrl: 1, vacuumResult: 1,
	}, func(_ mqtt.Client, msg mqtt.Message) { messages <- msg }))
	notBefore := time.Now().Unix()
	waitMQTTToken(t, client.Publish("/query/"+vacuum+"/uid/mova.vacuum.r2582a/eu/", 1, false,
		fmt.Sprintf(`{"id":1884,"did":%s,"data":{"method":"local.query_time"}}`, vacuum)))
	reply := awaitEvent(t, messages)
	var timeReply struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
		Params int64  `json:"params"`
	}
	if err := json.Unmarshal(reply.Payload(), &timeReply); err != nil || reply.Topic() != vacuumResult || reply.Retained() ||
		timeReply.ID != 1884 || timeReply.Method != "local.time" || timeReply.Params < notBefore || timeReply.Params > time.Now().Unix() {
		t.Fatalf("unexpected clock reply on %s: %s (%v)", reply.Topic(), reply.Payload(), err)
	}
	if msg := awaitEvent(t, messages); msg.Topic() != vacuumConfig {
		t.Fatalf("expected vacuum from query, got %s", msg.Topic())
	}
	waitMQTTToken(t, client.Publish("/status/"+mower+"/uid/mova.mower.g2529b/eu/", 1, false,
		fmt.Sprintf(`{"did":"%s","data":{"method":"properties_changed","params":[{"siid":3,"piid":1,"value":75}]}}`, mower)))
	if msg := awaitEvent(t, messages); msg.Topic() != mowerConfig || !strings.Contains(string(msg.Payload()), `"model":"mova.mower.g2529b"`) {
		t.Fatalf("expected separately identified mower, got %s: %s", msg.Topic(), msg.Payload())
	}
	replyToInitialVacuumRead(t, client, messages, vacuum)
	if msg := awaitEvent(t, messages); msg.Topic() != batteryTopic || string(msg.Payload()) != "15" {
		t.Fatalf("expected initial battery from query discovery, got %s: %s", msg.Topic(), msg.Payload())
	}
	waitMQTTToken(t, client.Publish("/status/"+vacuum+"/uid/mova.vacuum.r2582a/eu/", 1, false,
		`{"data":{"method":"properties_changed","params":[{"siid":3,"piid":1,"value":51}]}}`))
	if msg := awaitEvent(t, messages); msg.Topic() != batteryTopic || string(msg.Payload()) != "51" {
		t.Fatalf("expected battery for second vacuum, got %s: %s", msg.Topic(), msg.Payload())
	}
	waitMQTTToken(t, client.Publish(findRobotCommandTopic(mower), 1, false, "PRESS"))
	waitMQTTToken(t, client.Publish(findRobotCommandTopic(vacuum), 1, false, "PRESS"))
	msg := awaitEvent(t, messages)
	var req movaEnvelope[actionRequest]
	if err := json.Unmarshal(msg.Payload(), &req); err != nil || msg.Topic() != vacuumCtrl || req.Params.RobotID != vacuum || req.Params.AIID != 1 {
		t.Fatalf("expected locator only for the second vacuum, got %s: %s (%v)", msg.Topic(), msg.Payload(), err)
	}
	waitMQTTToken(t, client.Publish("/recv/"+vacuum+"/uid/mova.vacuum.r2582a/eu/", 1, false,
		fmt.Sprintf(`{"id":%d,"data":{"result":{"siid":7,"aiid":1,"code":0}}}`, req.ID)))
	select {
	case msg := <-messages:
		t.Fatalf("unexpected extra discovery or command: %s", msg.Topic())
	case <-time.After(200 * time.Millisecond):
	}
}

func checkKnownRobotAfterRestart(t *testing.T, brokerURL, serviceID, robotRegistryPath, robotID string) {
	t.Helper()
	robot := eventTestClient(t, brokerURL, "restart")
	commands, battery := make(chan mqtt.Message, 2), make(chan mqtt.Message, 2)
	waitMQTTToken(t, robot.Subscribe("/ctrl/"+robotID+"/", 1, func(_ mqtt.Client, msg mqtt.Message) { commands <- msg }))
	waitMQTTToken(t, robot.Subscribe(robotStateTopic(robotID, "battery"), 1, func(_ mqtt.Client, msg mqtt.Message) { battery <- msg }))
	if msg := awaitEvent(t, battery); !msg.Retained() || string(msg.Payload()) != "86" {
		t.Fatalf("expected old retained battery, got %s", msg.Payload())
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	defer func() {
		cancel()
		<-done
	}()
	go func() {
		defer close(done)
		runMQTT(ctx, config{MQTTURL: brokerURL, RobotID: robotID}, serviceOptions{}, serviceID, robotRegistryPath, &atomic.Bool{})
	}()
	// No robot status, query, or dev_start is published after restart before this read.
	replyToInitialVacuumRead(t, robot, commands, robotID)
	if msg := awaitEvent(t, battery); string(msg.Payload()) != "15" {
		t.Fatalf("expected refreshed battery after restart, got %s", msg.Payload())
	}
}

func replyToInitialVacuumRead(t *testing.T, robot mqtt.Client, commands chan mqtt.Message, robotID string) {
	t.Helper()
	values := map[propertyKey]int{{2, 1}: 2, {2, 2}: 0, {3, 1}: 15, {3, 2}: 1, {4, 7}: 0, {4, 25}: 0, {4, 2}: 17}
	for batch := range slices.Chunk(startupPropertyKeys(robotIdentity{model: v50Model}), 12) {
		msg := awaitEvent(t, commands)
		var req movaEnvelope[[]propertyRequest]
		if err := json.Unmarshal(msg.Payload(), &req); err != nil || msg.Topic() != "/ctrl/"+robotID+"/" || msg.Retained() || req.Method != "get_properties" || req.ID == 0 || len(req.Params) != len(batch) {
			t.Fatalf("unexpected request %s", msg.Payload())
		}
		var result []map[string]any
		for i, k := range batch {
			if req.Params[i] != (propertyRequest{robotID, k}) {
				t.Fatalf("unexpected property %+v", req.Params[i])
			}
			item := map[string]any{"siid": k.SIID, "piid": k.PIID, "code": -1}
			if v, ok := values[k]; ok {
				item["value"] = v
				item["code"] = 0
			}
			result = append(result, item)
		}
		body, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		waitMQTTToken(t, robot.Publish("/recv/"+robotID+"/uid/mova.vacuum.r2582a/eu/", 1, false, fmt.Sprintf(`{"id":%d,"data":{"result":%s}}`, req.ID, body)))
	}
}

func eventTestClient(t *testing.T, rawURL, name string) mqtt.Client {
	t.Helper()
	connection, err := broker.New(rawURL, "")
	if err != nil {
		t.Fatal(err)
	}
	client := mqtt.NewClient(connection.ClientOptions(name + "-" + rand.Text()[:12]))
	waitMQTTToken(t, client.Connect())
	t.Cleanup(func() { client.Disconnect(250) })
	return client
}

func awaitEvent[T any](t *testing.T, events <-chan T) T {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(8 * time.Second):
		t.Fatal("timed out waiting for MQTT event")
		var zero T
		return zero
	}
}

func integrationBroker(t *testing.T, envName string) string {
	t.Helper()
	if brokerURL := os.Getenv(envName); brokerURL != "" {
		return brokerURL
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	broker, err := mosquitto.Run(ctx, "eclipse-mosquitto:2.0.23")
	if broker != nil {
		t.Cleanup(func() {
			if err := testcontainers.TerminateContainer(broker); err != nil {
				t.Errorf("stop Mosquitto: %v", err)
			}
		})
	}
	if err != nil {
		t.Fatalf("start Mosquitto (requires Docker): %v", err)
	}
	brokerURL, err := broker.BrokerURL(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return brokerURL
}

func waitForOnlinePage(t *testing.T, client *http.Client, baseURL string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("read status page: %v", err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("status page returned %s, read error: %v", resp.Status, err)
		}
		if strings.Contains(string(body), "MQTT: connected") {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("expected the status page to report MQTT connected")
		case <-ticker.C:
		}
	}
}

func checkAvailability(t *testing.T, brokerURL, id, want string) {
	t.Helper()
	client := eventTestClient(t, brokerURL, "availability")
	messages := make(chan mqtt.Message, 1)
	waitMQTTToken(t, client.Subscribe("moha/"+id+"/availability", 1, func(_ mqtt.Client, msg mqtt.Message) { messages <- msg }))
	if msg := awaitEvent(t, messages); !msg.Retained() || string(msg.Payload()) != want {
		t.Fatalf("availability = %q (retained: %v), want retained %q", msg.Payload(), msg.Retained(), want)
	}
}

func waitMQTTToken(t *testing.T, token mqtt.Token) {
	t.Helper()
	if !token.WaitTimeout(5 * time.Second) {
		t.Fatal("MQTT operation timed out")
	}
	if err := token.Error(); err != nil {
		t.Fatal(err)
	}
}
