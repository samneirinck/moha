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

	"moha/internal/broker"
)

type publication struct {
	topic, payload string
	retained       bool
}

func mqttAnnouncements(bridgeID, availability string, robots map[string]robotIdentity, valetudo bool) []publication {
	// Clear the old retained discovery config so Home Assistant removes the
	// standalone Moha connectivity entity on upgrade.
	messages := []publication{{"homeassistant/binary_sensor/" + bridgeID + "_connectivity/config", "", true}}
	for _, robotID := range slices.Sorted(maps.Keys(robots)) {
		robot := robots[robotID]
		messages = append(messages, homeAssistantDiscovery(robot, availability, valetudo)...)
		if robot.firmware != "" {
			messages = append(messages, publication{robotStateTopic(robotID, "firmware"), robot.firmware, true})
		}
	}
	return append(messages, publication{availability, "online", true})
}

func runMQTT(ctx context.Context, cfg config, options serviceOptions, bridgeID, robotRegistryPath string, online *atomic.Bool) {
	connection, err := cfg.broker()
	if err != nil {
		slog.Error("invalid MQTT settings", "error", err)
		return
	}
	registry, err := loadRobotRegistry(robotRegistryPath, connection.Endpoint())
	if err != nil {
		slog.Warn("could not load robot registry; using live discovery", "error", err)
	}
	// A configured robot ID seeds discovery; it does not restrict discovery or identify the model.
	if _, known := registry.robots[cfg.RobotID]; cfg.RobotID != "" && !known {
		registry.robots[cfg.RobotID] = robotIdentity{robotID: cfg.RobotID}
	}
	availability := "moha/" + bridgeID + "/availability"
	for ctx.Err() == nil {
		lost := make(chan error, 1)
		opts := connection.ClientOptions(bridgeID).
			SetWill(availability, "offline", 1, true).
			SetConnectionLostHandler(func(_ mqtt.Client, err error) { lost <- err })

		err := mqttSession(ctx, mqtt.NewClient(opts), lost, cfg, options, mqttAnnouncements(bridgeID, availability, registry.robots, options.valetudoMap), availability, registry, online)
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

func mqttSession(ctx context.Context, client mqtt.Client, lost <-chan error, cfg config, options serviceOptions, messages []publication, availability string, registry *robotRegistry, online *atomic.Bool) error {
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
	findRequests := make(findRobotRequests)
	var sessionWorkers sync.WaitGroup
	startupReadResults := make(chan startupPropertyRead)
	// Keep vacuum commands ordered without blocking discovery or telemetry.
	type vacuumJob struct{ pending string }
	vacuumJobs := make(map[string]*vacuumJob)
	type vacuumResult struct {
		robotID, commandName string
		started              time.Time
		update               publication
		mapReply             json.RawMessage
		err                  error
	}
	vacuumResults := make(chan vacuumResult)
	startVacuumCommand := func(robotID string, cmd vacuumCommand) {
		robot := registry.robots[robotID]
		vacuumJobs[robotID] = &vacuumJob{}
		target := cfg.forRobot(robotID)
		sessionWorkers.Go(func() {
			requestCtx, stop := context.WithTimeout(ctx, movaCommandTimeout)
			defer stop()
			started := time.Now()
			update, reply, err := robot.applyVacuumCommand(requestCtx, target, cmd)
			select {
			case vacuumResults <- vacuumResult{robotID, cmd.commandName, started, update, reply, err}:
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
	startVolume := func(robotID string, level int) {
		robot := registry.robots[robotID]
		volumeJobs[robotID] = &volumeJob{}
		target := cfg.forRobot(robotID)
		sessionWorkers.Go(func() {
			requestCtx, stop := context.WithTimeout(ctx, 2*movaCommandTimeout)
			defer stop()
			update, err := robot.writeVolume(requestCtx, target, level)
			select {
			case volumeResults <- volumeResult{robotID, update, err}:
			case <-ctx.Done():
			}
		})
	}
	snapshots := make(startupReads)
	startStartupRead := func(robot robotIdentity) {
		if !snapshots.begin(robot) {
			return
		}
		target := cfg.forRobot(robot.robotID)
		sessionWorkers.Go(func() { readStartupProperties(ctx, target, robot, startupReadResults) })
	}
	defer func() {
		cancel(nil)
		sessionWorkers.Wait()
	}()
	inbox := make(chan mqtt.Message, 32)
	if err := subscribeSessionTopics(ctx, client, inbox, cancel); err != nil {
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
	unknown := &unknownLog{logger: slog.Default()}
	var mapTick <-chan time.Time
	mapsOnDisk := savedMapWatcher{dir: options.savedMapDir, valetudo: options.valetudoMap, skipPNG: !options.publishSavedMapPNG, seen: make(map[string]os.FileInfo)}
	vacuumStates := make(map[string]*vacuumEntityState)
	stateFor := func(robotID string) *vacuumEntityState {
		if vacuumStates[robotID] == nil {
			vacuumStates[robotID] = &vacuumEntityState{}
		}
		return vacuumStates[robotID]
	}
	publishTelemetry := func(robot robotIdentity, update publication) error {
		if options.valetudoMap && robot.profile().maps {
			if cameraUpdate, ok := valetudoTelemetry(robot.robotID, update); ok {
				if err := publish(ctx, client, cameraUpdate); err != nil {
					return err
				}
			}
		}
		if robot.profile().vacuumEntityControls {
			state := stateFor(robot.robotID)
			if state.observe(robot.robotID, update) {
				merged := state.publication(robot.robotID)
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
		robotID string
		started time.Time
		reply   json.RawMessage
	}
	liveResults := make(chan liveResult)
	pollLiveMap := func(robot robotIdentity) {
		if !mapsOnDisk.valetudo || !robot.profile().maps {
			return
		}
		now := time.Now()
		if _, hasSavedMap := mapsOnDisk.cached[robot.robotID]; !hasSavedMap || !mapsOnDisk.live[robot.robotID].beginPoll(now) {
			return
		}
		target := cfg.forRobot(robot.robotID)
		sessionWorkers.Go(func() {
			requestCtx, stop := context.WithTimeout(ctx, movaCommandTimeout)
			defer stop()
			reply, _ := sendMapRequest(requestCtx, target, liveMapInput)
			select {
			case liveResults <- liveResult{robot.robotID, now, reply}:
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
			if robot.profile().vacuumEntityControls && robot.profile().maps {
				state := stateFor(robot.robotID)
				if state.setRooms(mapsOnDisk.cached[robot.robotID].rooms) {
					if err := publish(ctx, client, state.publication(robot.robotID)); err != nil {
						return err
					}
				}
			}
			pollLiveMap(robot)
		}
		return nil
	}
	if options.savedMapDir != "" {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		mapTick = ticker.C
		if err := scanMaps(); err != nil {
			return err
		}
	}
	for _, robot := range robots {
		startStartupRead(robot)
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
			job := vacuumJobs[result.robotID]
			delete(vacuumJobs, result.robotID)
			if result.err != nil {
				slog.Warn("vacuum command failed", "device_id", result.robotID, "command", result.commandName, "error", result.err)
			} else if result.update.topic != "" {
				snapshots.recordUpdate(result.robotID, result.update.topic)
				if err := publishTelemetry(robots[result.robotID], result.update); err != nil {
					return err
				}
			} else if len(result.mapReply) > 0 && mapsOnDisk.dir != "" {
				l := mapsOnDisk.liveFor(result.robotID)
				if l.canApplyReply(result.started) {
					mapsOnDisk.observeMapReply(result.robotID, result.mapReply, result.started)
				}
			}
			if job.pending != "" {
				startVacuumCommand(result.robotID, vacuumCommand{commandName: job.pending})
			}
		case result := <-liveResults:
			l := mapsOnDisk.liveFor(result.robotID)
			l.polling = false
			if l.active && len(result.reply) > 0 && l.canApplyReply(result.started) {
				mapsOnDisk.observeMapReply(result.robotID, result.reply, result.started)
			}
		case result := <-volumeResults:
			job := volumeJobs[result.robotID]
			delete(volumeJobs, result.robotID)
			if result.err != nil {
				slog.Warn("volume request failed", "device_id", result.robotID, "error", result.err)
			} else if !job.pushed {
				snapshots.recordUpdate(result.robotID, result.update.topic)
				if err := publish(ctx, client, result.update); err != nil {
					return err
				}
			}
			if job.pending != 0 {
				startVolume(result.robotID, job.pending)
			}
		case result := <-startupReadResults:
			robot := robots[result.robotID]
			now := time.Now()
			for _, update := range snapshots.finish(result) {
				mapsOnDisk.observeVacuumState(robot, update, now)
				if err := publishTelemetry(robot, update); err != nil {
					return err
				}
			}
		case msg := <-inbox:
			if robotID, cmd := registry.vacuumTarget(msg.Topic(), msg.Payload(), msg.Retained()); robotID != "" {
				if job := vacuumJobs[robotID]; job != nil {
					job.pending = queueVacuumCommand(job.pending, cmd.commandName)
					continue
				}
				if cmd.commandName == vacuumSpot && !cmd.bindSpot(mapsOnDisk.cached[robotID], stateFor(robotID), mapsOnDisk.live[robotID], time.Now()) {
					slog.Warn("spot clean refused: needs fresh on-map pose while idle or paused", "device_id", robotID)
					continue
				}
				if cmd.commandName == vacuumCleanSegment && !cmd.bindRooms(mapsOnDisk.cached[robotID]) {
					slog.Warn("room clean rejected: requested rooms not on local saved map", "device_id", robotID)
					continue
				}
				startVacuumCommand(robotID, cmd)
				continue
			}
			if robotID, level := volumeTarget(msg.Topic(), msg.Payload(), msg.Retained()); robotID != "" {
				if robots[robotID].profile().speakerVolume {
					if job := volumeJobs[robotID]; job != nil {
						job.pending = level
					} else {
						startVolume(robotID, level)
					}
				}
				continue
			}
			if robotID := findRobotTarget(msg.Topic(), msg.Payload(), msg.Retained()); robotID != "" {
				if robots[robotID].isVacuum() {
					if done, accepted := findRequests.begin(robotID, time.Now()); accepted {
						sessionWorkers.Go(func() { runFindRobotPress(ctx, cfg.forRobot(robotID), done) })
					}
				}
				continue
			}
			traffic, updates, ok := unknown.inspect(msg.Topic(), msg.Payload(), msg.Retained(), robots, options.capture)
			if !ok {
				continue
			}
			if err := handleRobotMessage(ctx, client, traffic, availability, registry, options); err != nil {
				return err
			}
			robot := traffic.robot
			startStartupRead(robot)
			now := time.Now()
			if robot.isVacuum() && traffic.channel == "status" {
				mapsOnDisk.observeMapPush(traffic, now)
			}
			for _, update := range updates {
				mapsOnDisk.observeVacuumState(robot, update, now)
				if job := volumeJobs[robot.robotID]; job != nil && update.topic == robotStateTopic(robot.robotID, "volume") {
					job.pushed = true
				}
				snapshots.recordUpdate(robot.robotID, update.topic)
				if err := publishTelemetry(robot, update); err != nil {
					return err
				}
			}
		}
	}
	return context.Cause(ctx)
}

func handleRobotMessage(ctx context.Context, client mqtt.Client, traffic robotMessage, availability string, registry *robotRegistry, options serviceOptions) error {
	robot := traffic.robot
	previous := registry.robots[robot.robotID]
	now := time.Now()
	if reply, ok := traffic.reply(now); ok {
		if err := publish(ctx, client, reply); err != nil {
			return err
		}
	}
	if reply, ok := options.uploads.reply(traffic); ok {
		if err := publish(ctx, client, reply); err != nil {
			return err
		}
	}
	if robot.firmware == "" {
		robot.firmware = previous.firmware
	}
	if err := registry.remember(robot, now); err != nil {
		slog.Warn("could not persist robot registry", "device_id", robot.robotID, "error", err)
	}
	if previous.model == "" {
		slog.Info("discovered robot", "device_id", robot.robotID, "model", robot.model)
		for _, config := range homeAssistantDiscovery(robot, availability, options.valetudoMap) {
			if err := publish(ctx, client, config); err != nil {
				return err
			}
		}
	}
	if robot.firmware != "" && robot.firmware != previous.firmware {
		if err := publish(ctx, client, publication{robotStateTopic(robot.robotID, "firmware"), robot.firmware, true}); err != nil {
			return err
		}
	}
	return nil
}

func publish(ctx context.Context, client mqtt.Client, msg publication) error {
	return broker.Wait(ctx, client.Publish(msg.topic, 1, msg.retained, msg.payload))
}

func subscribeSessionTopics(ctx context.Context, client mqtt.Client, inbox chan<- mqtt.Message, cancel context.CancelCauseFunc) error {
	filters := map[string]byte{
		"/pair/+/#": 2, "/status/+/#": 2, "/query/+/#": 2,
		findRobotCommandTopic("+"): 0, volumeCommandTopic("+"): 0, vacuumCommandTopic("+"): 0,
		robotTopicPrefix + "+" + cleaningModeSuffix: 0,
		robotTopicPrefix + "+/settings/+/set":       0,
		robotTopicPrefix + "+" + vacuumFanSuffix:    0, robotTopicPrefix + "+" + vacuumSegmentsSuffix: 0, robotTopicPrefix + "+" + vacuumCustomSuffix: 0,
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
	if err := broker.Wait(ctx, subscription); err != nil {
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
