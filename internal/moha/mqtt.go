package moha

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type publication struct {
	topic, payload string
	retained       bool
}

func mqttAnnouncements(id, availability string, robots map[string]movaRobot, valetudo bool) []publication {
	// Clear the old retained discovery config so Home Assistant removes the
	// standalone Moha connectivity entity on upgrade.
	messages := []publication{{"homeassistant/binary_sensor/" + id + "_connectivity/config", "", true}}
	for _, did := range slices.Sorted(maps.Keys(robots)) {
		robot := robots[did]
		messages = append(messages, movaDiscovery(robot, availability, valetudo)...)
		if robot.firmware != "" {
			messages = append(messages, publication{movaStateTopic(did, "firmware"), robot.firmware, true})
		}
	}
	return append(messages, publication{availability, "online", true})
}

func runMQTT(ctx context.Context, cfg config, id, devicesPath string, online *atomic.Bool) {
	broker, err := cfg.broker()
	if err != nil {
		slog.Error("invalid MQTT settings", "error", err)
		return
	}
	registry, err := loadDevices(devicesPath, broker.endpoint)
	if err != nil {
		slog.Warn("could not load robot registry; using live discovery", "error", err)
	}
	// A configured DID is a seed, not an allowlist or a declaration of model.
	if _, known := registry.robots[cfg.MOVADeviceID]; cfg.MOVADeviceID != "" && !known {
		registry.robots[cfg.MOVADeviceID] = movaRobot{did: cfg.MOVADeviceID}
	}
	availability := "moha/" + id + "/availability"
	for ctx.Err() == nil {
		lost := make(chan error, 1)
		opts := clientOptions(broker, id).
			SetWill(availability, "offline", 1, true).
			SetConnectionLostHandler(func(_ mqtt.Client, err error) { lost <- err })

		err := mqttSession(ctx, mqtt.NewClient(opts), lost, cfg, mqttAnnouncements(id, availability, registry.robots, cfg.valetudoMap), availability, registry, online)
		if ctx.Err() != nil {
			return
		}
		slog.Warn("MQTT unavailable; retrying in 5s", "error", err)
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

func clientOptions(broker brokerSettings, id string) *mqtt.ClientOptions {
	return mqtt.NewClientOptions().
		AddBroker(broker.endpoint).
		SetClientID(id).
		SetUsername(broker.username).
		SetPassword(broker.password).
		SetTLSConfig(broker.tlsConfig).
		SetProtocolVersion(4). // MQTT 3.1.1
		SetAutoReconnect(false).
		SetConnectTimeout(3 * time.Second).
		SetWriteTimeout(3 * time.Second).
		SetKeepAlive(15 * time.Second).
		SetPingTimeout(5 * time.Second)
}

func waitMQTT(ctx context.Context, token mqtt.Token) error {
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-timer.C:
		return errors.New("MQTT operation timed out")
	case <-token.Done():
		return token.Error()
	}
}

func mqttSession(ctx context.Context, client mqtt.Client, lost <-chan error, cfg config, messages []publication, availability string, registry *deviceRegistry, online *atomic.Bool) error {
	token := client.Connect()
	token.Wait() // A single attempt, bounded by the MQTT client's connect timeout.
	if err := token.Error(); err != nil {
		return err
	}
	defer func() {
		online.Store(false)
		if client.IsConnectionOpen() {
			client.Publish(availability, 1, true, "offline").WaitTimeout(2 * time.Second)
		}
		client.Disconnect(250)
	}()

	ctx, cancel := context.WithCancelCause(ctx)
	type findJob struct {
		done    chan struct{}
		started time.Time
	}
	findJobs := make(map[string]findJob)
	var initialWorkers sync.WaitGroup
	initialResults := make(chan initialProperties)
	// Keep vacuum commands ordered without blocking discovery or telemetry.
	type vacuumJob struct{ pending string }
	vacuumJobs := make(map[string]*vacuumJob)
	type vacuumResult struct {
		did, word string
		started   time.Time
		update    publication
		mapReply  json.RawMessage
		err       error
	}
	vacuumResults := make(chan vacuumResult)
	startVacuumCommand := func(did string, cmd nativeVacuumCommand) {
		vacuumJobs[did] = &vacuumJob{}
		target := cfg
		target.MOVADeviceID = did
		initialWorkers.Go(func() {
			requestCtx, stop := context.WithTimeout(ctx, movaCommandTimeout)
			defer stop()
			started := time.Now()
			update, reply, err := sendNativeVacuumCommand(requestCtx, target, cmd)
			select {
			case vacuumResults <- vacuumResult{did, cmd.word, started, update, reply, err}:
			case <-ctx.Done():
			}
		})
	}
	// Serialize writes per robot. If the slider moves again during a write,
	// keep the latest requested level rather than queuing obsolete values.
	type volumeJob struct {
		pending int
		pushed  bool
	}
	volumeJobs := make(map[string]*volumeJob)
	volumeResults := make(chan volumeResult)
	startVolume := func(did string, level int) {
		volumeJobs[did] = &volumeJob{}
		target := cfg
		target.MOVADeviceID = did
		initialWorkers.Go(func() {
			requestCtx, stop := context.WithTimeout(ctx, 2*movaCommandTimeout)
			defer stop()
			update, err := writeVolume(requestCtx, target, level)
			select {
			case volumeResults <- volumeResult{did, update, err}:
			case <-ctx.Done():
			}
		})
	}
	// A nil entry records a completed attempt. During a read, remember which
	// state topics got pushes so the initial snapshot cannot overwrite them.
	initialReads := make(map[string]map[string]bool)
	startInitialRead := func(robot movaRobot) {
		if _, attempted := initialReads[robot.did]; attempted || !robot.isVacuum() {
			return
		}
		initialReads[robot.did] = make(map[string]bool)
		target := cfg
		target.MOVADeviceID = robot.did
		initialWorkers.Go(func() { readInitialVacuum(ctx, target, robot, initialResults) })
	}
	defer func() {
		cancel(nil)
		for _, job := range findJobs {
			<-job.done
		}
		initialWorkers.Wait()
	}()
	inbox := make(chan mqtt.Message, 32)
	if err := subscribeMOVA(ctx, client, inbox, cancel); err != nil {
		return err
	}
	for _, msg := range messages {
		if err := publish(ctx, client, msg); err != nil {
			return err
		}
	}
	online.Store(true)
	slog.Info("connected to MQTT broker")
	robots := registry.robots
	var mapTick <-chan time.Time
	mapsOnDisk := savedMapWatcher{dir: cfg.savedMapDir, valetudo: cfg.valetudoMap, skipPNG: !cfg.publishSavedMapPNG, seen: make(map[string]os.FileInfo)}
	nativeStates := make(map[string]*nativeVacuumState)
	stateFor := func(did string) *nativeVacuumState {
		if nativeStates[did] == nil {
			nativeStates[did] = &nativeVacuumState{}
		}
		return nativeStates[did]
	}
	publishTelemetry := func(robot movaRobot, update publication) error {
		if robot.model == v50Model {
			state := stateFor(robot.did)
			if state.observe(robot.did, update) {
				merged := state.publication(robot.did)
				if update.topic == merged.topic {
					return publish(ctx, client, merged)
				}
				if err := publish(ctx, client, merged); err != nil {
					return err
				}
			}
		}
		return publish(ctx, client, update)
	}
	type liveResult struct {
		did     string
		started time.Time
		reply   json.RawMessage
	}
	liveResults := make(chan liveResult)
	pollLiveMap := func(robot movaRobot) {
		if !mapsOnDisk.valetudo || robot.model != v50Model {
			return
		}
		now := time.Now()
		l := mapsOnDisk.live[robot.did]
		if _, ok := mapsOnDisk.cached[robot.did]; !ok || l == nil || !l.active || l.polling || now.Sub(l.lastPoll) < liveMapPollInterval || (l.current(now).valid && now.Sub(l.poseAt) < liveMapPollInterval) {
			return
		}
		l.lastPoll, l.polling = now, true
		target := cfg
		target.MOVADeviceID = robot.did
		initialWorkers.Go(func() {
			requestCtx, stop := context.WithTimeout(ctx, movaCommandTimeout)
			defer stop()
			reply, _ := sendMapRequest(requestCtx, target, liveMapInput)
			select {
			case liveResults <- liveResult{robot.did, now, reply}:
			case <-ctx.Done():
			}
		})
	}
	scanMaps := func() error {
		for _, robot := range robots {
			for _, msg := range mapsOnDisk.scan(robot, availability) {
				if err := publish(ctx, client, msg); err != nil {
					return err
				}
			}
			if robot.model == v50Model {
				state := stateFor(robot.did)
				if state.setRooms(mapsOnDisk.cached[robot.did].rooms) {
					if err := publish(ctx, client, state.publication(robot.did)); err != nil {
						return err
					}
				}
			}
			pollLiveMap(robot)
		}
		return nil
	}
	if cfg.savedMapDir != "" {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		mapTick = ticker.C
		if err := scanMaps(); err != nil {
			return err
		}
	}
	for _, robot := range robots {
		startInitialRead(robot)
	}
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case err := <-lost:
			return err
		case <-mapTick:
			if err := scanMaps(); err != nil {
				return err
			}
		case result := <-vacuumResults:
			job := vacuumJobs[result.did]
			delete(vacuumJobs, result.did)
			if result.err != nil {
				slog.Warn("vacuum command failed", "device_id", result.did, "command", result.word, "error", result.err)
			} else if result.update.topic != "" {
				if pushed := initialReads[result.did]; pushed != nil {
					pushed[result.update.topic] = true
				}
				if err := publishTelemetry(robots[result.did], result.update); err != nil {
					return err
				}
			} else if len(result.mapReply) > 0 && mapsOnDisk.dir != "" {
				l := mapsOnDisk.liveFor(result.did)
				if !l.poseAt.After(result.started) && !l.refAt.After(result.started) {
					mapsOnDisk.observeMapReply(result.did, result.mapReply, result.started)
				}
			}
			if job.pending != "" {
				startVacuumCommand(result.did, nativeVacuumCommand{word: job.pending})
			}
		case result := <-liveResults:
			l := mapsOnDisk.liveFor(result.did)
			l.polling = false
			if l.active && len(result.reply) > 0 && !l.poseAt.After(result.started) && !l.refAt.After(result.started) {
				mapsOnDisk.observeMapReply(result.did, result.reply, result.started)
			}
		case result := <-volumeResults:
			job := volumeJobs[result.did]
			delete(volumeJobs, result.did)
			if result.err != nil {
				slog.Warn("volume request failed", "device_id", result.did, "error", result.err)
			} else if !job.pushed {
				if pushed := initialReads[result.did]; pushed != nil {
					pushed[result.update.topic] = true
				}
				if err := publish(ctx, client, result.update); err != nil {
					return err
				}
			}
			if job.pending != 0 {
				startVolume(result.did, job.pending)
			}
		case result := <-initialResults:
			for _, update := range result.updates {
				if !initialReads[result.did][update.topic] {
					mapsOnDisk.observeVacuumState(robots[result.did], update)
					if err := publishTelemetry(robots[result.did], update); err != nil {
						return err
					}
				}
			}
			initialReads[result.did] = nil
		case msg := <-inbox:
			if did, word := vacuumCommandTarget(msg.Topic(), msg.Payload(), msg.Retained()); did != "" {
				if robots[did].model == v50Model {
					if job := vacuumJobs[did]; job != nil {
						job.pending = queueVacuumCommand(job.pending, word)
					} else {
						cmd := nativeVacuumCommand{word: word}
						if word != vacuumSpot || cmd.bindSpot(mapsOnDisk.cached[did], stateFor(did), mapsOnDisk.live[did], time.Now()) {
							startVacuumCommand(did, cmd)
						} else {
							slog.Warn("spot clean refused: needs fresh on-map pose while idle or paused", "device_id", did)
						}
					}
				}
				continue
			}
			if did, cmd := nativeVacuumTarget(msg.Topic(), msg.Payload(), msg.Retained()); did != "" {
				if robots[did].model != v50Model || vacuumJobs[did] != nil {
					continue
				}
				if cmd.word == vacuumCleanSegment && !cmd.bindRooms(mapsOnDisk.cached[did]) {
					slog.Warn("room clean rejected: requested rooms not on local saved map", "device_id", did)
					continue
				}
				startVacuumCommand(did, cmd)
				continue
			}
			if did, level := volumeTarget(msg.Topic(), msg.Payload(), msg.Retained()); did != "" {
				if robots[did].model == v50Model {
					if job := volumeJobs[did]; job != nil {
						job.pending = level
					} else {
						startVolume(did, level)
					}
				}
				continue
			}
			if did := findRobotTarget(msg.Topic(), msg.Payload(), msg.Retained()); did != "" {
				if !robots[did].isVacuum() {
					continue
				}
				if job, exists := findJobs[did]; exists {
					if time.Since(job.started) < 3*time.Second {
						continue
					}
					select {
					case <-job.done:
					default:
						continue
					}
				}
				job := findJob{done: make(chan struct{}), started: time.Now()}
				findJobs[did] = job
				target := cfg
				target.MOVADeviceID = did
				go runFindRobotPress(ctx, target, job.done)
				continue
			}
			traffic, ok := parseMOVATraffic(msg.Topic(), msg.Payload(), msg.Retained())
			if !ok {
				continue
			}
			if previous := robots[traffic.robot.did]; previous.model != "" && previous.model != traffic.robot.model {
				continue // Do not change capabilities based on conflicting traffic for the same DID.
			}
			if err := handleMOVATraffic(ctx, client, traffic, availability, registry, cfg); err != nil {
				return err
			}
			robot := traffic.robot
			startInitialRead(robot)
			if robot.isVacuum() && traffic.topicKind == "status" {
				mapsOnDisk.observeMapPush(traffic, time.Now())
				for _, update := range movaStateUpdates(robot, msg.Topic(), msg.Payload()) {
					mapsOnDisk.observeVacuumState(robot, update)
					if job := volumeJobs[robot.did]; job != nil && update.topic == movaStateTopic(robot.did, "volume") {
						job.pushed = true
					}
					if pushed := initialReads[robot.did]; pushed != nil {
						pushed[update.topic] = true
					}
					if err := publishTelemetry(robot, update); err != nil {
						return err
					}
				}
			}
		}
	}
	return context.Cause(ctx)
}

func handleMOVATraffic(ctx context.Context, client mqtt.Client, traffic movaTraffic, availability string, registry *deviceRegistry, cfg config) error {
	robot := traffic.robot
	previous := registry.robots[robot.did]
	if reply, ok := traffic.reply(time.Now()); ok {
		if err := publish(ctx, client, reply); err != nil {
			return err
		}
	}
	if reply, ok := cfg.uploads.reply(traffic); ok {
		if err := publish(ctx, client, reply); err != nil {
			return err
		}
	}
	if robot.firmware == "" {
		robot.firmware = previous.firmware
	}
	if err := registry.remember(robot); err != nil {
		slog.Warn("could not persist robot registry", "device_id", robot.did, "error", err)
	}
	if previous.model == "" {
		slog.Info("detected MOVA robot", "device_id", robot.did, "model", robot.model)
		for _, config := range movaDiscovery(robot, availability, cfg.valetudoMap) {
			if err := publish(ctx, client, config); err != nil {
				return err
			}
		}
	}
	if robot.firmware != "" && robot.firmware != previous.firmware {
		if err := publish(ctx, client, publication{movaStateTopic(robot.did, "firmware"), robot.firmware, true}); err != nil {
			return err
		}
	}
	return nil
}

// Use the same one-shot request as the CLI without blocking the discovery and status loop.
func runFindRobotPress(ctx context.Context, cfg config, done chan<- struct{}) {
	defer close(done)
	requestCtx, cancel := context.WithTimeout(ctx, movaCommandTimeout)
	defer cancel()
	if _, err := findRobot(requestCtx, cfg); err != nil {
		if ctx.Err() == nil {
			slog.Warn("Find Robot request failed", "device_id", cfg.MOVADeviceID, "error", err)
		}
		return
	}
	slog.Info("Find Robot accepted", "device_id", cfg.MOVADeviceID)
}

func publish(ctx context.Context, client mqtt.Client, msg publication) error {
	return waitMQTT(ctx, client.Publish(msg.topic, 1, msg.retained, msg.payload))
}

func subscribeMOVA(ctx context.Context, client mqtt.Client, inbox chan<- mqtt.Message, cancel context.CancelCauseFunc) error {
	filters := map[string]byte{
		"/pair/+/#": 2, "/status/+/#": 2, "/query/+/#": 2,
		findRobotCommandTopic("+"): 0, volumeCommandTopic("+"): 0, vacuumCommandTopic("+"): 0,
		movaTopicPrefix + "+" + cleaningModeSuffix: 0,
		movaTopicPrefix + "+/settings/+/set":       0,
		movaTopicPrefix + "+" + vacuumFanSuffix:    0, movaTopicPrefix + "+" + vacuumSegmentsSuffix: 0, movaTopicPrefix + "+" + vacuumCustomSuffix: 0,
	}
	subscription := client.SubscribeMultiple(filters, func(_ mqtt.Client, msg mqtt.Message) {
		// Never publish or wait from Paho's dispatch callback.
		if len(msg.Payload()) > 256<<10 {
			return
		}
		select {
		case <-ctx.Done():
		case inbox <- msg:
		default:
			cancel(errors.New("MOVA event backlog full"))
		}
	})
	if err := waitMQTT(ctx, subscription); err != nil {
		return err
	}
	sub, ok := subscription.(*mqtt.SubscribeToken)
	if !ok {
		return errors.New("missing MOVA subscription result")
	}
	result := sub.Result()
	for filter := range filters {
		if qos, granted := result[filter]; !granted || qos > 2 {
			return errors.New("broker rejected MOVA subscription")
		}
	}
	return nil
}
