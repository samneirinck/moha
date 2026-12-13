//go:build integration

package moha

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

func connectFakeRobot(t *testing.T, brokerURL string, r *fakeRobot) mqtt.Client {
	t.Helper()
	client := eventTestClient(t, brokerURL, "sim-"+r.robotID)
	commands := make(chan mqtt.Message, 16)
	ctx, cancel := context.WithCancel(t.Context())
	waitMQTTToken(t, client.Subscribe("/ctrl/"+r.robotID+"/", 1, func(_ mqtt.Client, msg mqtt.Message) {
		select {
		case commands <- msg:
		case <-ctx.Done():
		}
	}))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case msg := <-commands:
				if msg.Retained() {
					t.Errorf("retained command to %s", r.robotID)
					continue
				}
				replies, err := r.handle(msg.Payload())
				if err != nil {
					t.Error(err)
					continue
				}
				for _, p := range replies {
					if err := publish(ctx, client, p); err != nil && ctx.Err() == nil {
						t.Errorf("fake robot %s: %v", r.robotID, err)
					}
				}
			}
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
	boot := r.boot()
	waitMQTTToken(t, client.Publish(boot.topic, 1, false, boot.payload))
	return client
}

func checkSimulatedFleet(t *testing.T, brokerURL string) {
	stamp := time.Now().UnixNano()
	v := fakeV50(strconv.FormatInt(stamp, 10))
	m := fakeLiDAX(strconv.FormatInt(stamp+1, 10))
	ha := eventTestClient(t, brokerURL, "sim-ha")
	states := make(chan mqtt.Message, 32)
	volume := make(chan mqtt.Message, 8)
	firmware := make(chan mqtt.Message, 8)
	for topic, ch := range map[string]chan mqtt.Message{
		"moha/mova/" + v.robotID + "/vacuum":   states,
		"moha/mova/" + v.robotID + "/volume":   volume,
		"moha/mova/" + m.robotID + "/firmware": firmware,
	} {
		waitMQTTToken(t, ha.Subscribe(topic, 1, func(_ mqtt.Client, msg mqtt.Message) { ch <- msg }))
	}
	connectFakeRobot(t, brokerURL, v)
	mower := connectFakeRobot(t, brokerURL, m)
	if got := string(awaitEvent(t, firmware).Payload()); got != "test-1" {
		t.Fatalf("mower firmware: %s", got)
	}
	unknown := m.status(propertyKey{80, 1}, 75)
	waitMQTTToken(t, mower.Publish(unknown.topic, 1, false, unknown.payload))
	waitMQTTToken(t, ha.Publish("moha/mova/"+m.robotID+"/vacuum/set", 1, false, "start"))
	if got := string(awaitEvent(t, volume).Payload()); got != "35" {
		t.Fatalf("startup volume: %s", got)
	}
	waitMQTTToken(t, ha.Publish("moha/mova/"+v.robotID+"/volume/set", 1, false, "62"))
	if got := string(awaitEvent(t, volume).Payload()); got != "62" {
		t.Fatalf("volume after write and readback: %s", got)
	}
	for _, step := range []struct{ command, state string }{
		{"start", "cleaning"}, {"pause", "paused"}, {"stop", "idle"}, {"return_to_base", "returning"},
	} {
		waitMQTTToken(t, ha.Publish("moha/mova/"+v.robotID+"/vacuum/set", 1, false, step.command))
		for {
			msg := awaitEvent(t, states)
			var state struct {
				State string `json:"state"`
			}
			if err := json.Unmarshal(msg.Payload(), &state); err != nil {
				t.Fatal(err)
			}
			if state.State == step.state {
				break
			}
			if step.command != "start" || state.State != "idle" {
				t.Fatalf("%s: unexpected vacuum state %s", step.command, msg.Payload())
			}
		}
	}
}
