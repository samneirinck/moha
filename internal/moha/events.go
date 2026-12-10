package moha

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// mqttEvent holds the original payload bytes in a string so local handling
// can't mutate what is forwarded. The payload need not be UTF-8 or JSON.
type mqttEvent struct {
	Topic    string
	Payload  string
	QoS      byte
	Retained bool
}

// handleMQTTEvent is where Moha-specific processing belongs. Keep it quick;
// the bridge handles events in order. Don't log the payload by default.
func handleMQTTEvent(event mqttEvent) {
	slog.Debug("received MQTT event", "topic", event.Topic, "bytes", len(event.Payload), "qos", event.QoS)
}

func runEvents(ctx context.Context, cfg config, deviceID string, handle func(mqttEvent)) {
	source, err := cfg.broker()
	if err != nil {
		slog.Error("invalid MQTT event source", "error", err)
		return
	}
	var destination *brokerSettings
	if cfg.MQTTForwardURL != "" {
		settings, err := newBrokerSettings(cfg.MQTTForwardURL, cfg.MQTTForwardCAPEM)
		if err != nil {
			slog.Error("invalid MQTT event destination", "error", err)
			return
		}
		destination = &settings
	}

	// Separate from the discovery connection, so destination failures don't
	// affect Home Assistant availability. Keep the ID short and stable.
	hash := sha256.Sum256([]byte(deviceID))
	id := fmt.Sprintf("moha-events-%x", hash[:5])
	for ctx.Err() == nil {
		err := consumeEvents(ctx, source, destination, id, cfg.MQTTTopicFilter, handle)
		if ctx.Err() != nil {
			return
		}
		slog.Warn("MQTT event subscription interrupted; retrying in 5s", "error", err)
		if !waitEventRetry(ctx) {
			return
		}
	}
}

func consumeEvents(ctx context.Context, source brokerSettings, destination *brokerSettings, id, filter string, handle func(mqttEvent)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	client := mqtt.NewClient(clientOptions(source, id).
		SetAutoAckDisabled(true).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) { cancel(err) }))
	token := client.Connect()
	token.Wait()
	if err := token.Error(); err != nil {
		return err
	}
	defer func() {
		cancel(nil)
		client.Disconnect(250)
	}()

	// Never block Paho's dispatch callback on a slow destination. If the
	// backlog fills, break the session and report it rather than grow forever.
	inbox := make(chan mqtt.Message, 64)
	subscription := client.Subscribe(filter, 2, func(_ mqtt.Client, msg mqtt.Message) {
		select {
		case <-ctx.Done():
		case inbox <- msg:
		default:
			cancel(errors.New("MQTT event backlog full"))
		}
	})
	if err := waitMQTT(ctx, subscription); err != nil {
		return err
	}
	sub, ok := subscription.(*mqtt.SubscribeToken)
	if !ok {
		return errors.New("missing MQTT subscription result")
	}
	qos, granted := sub.Result()[filter]
	if !granted || qos > 2 {
		return errors.New("source broker rejected MQTT topic subscription")
	}
	slog.Info("subscribed to MQTT events", "filter", filter, "forwarding", destination != nil)

	var forwarder *eventForwarder
	if destination != nil {
		forwarder = &eventForwarder{broker: *destination, id: id}
		defer forwarder.close()
	}
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case msg := <-inbox:
			event := mqttEvent{msg.Topic(), string(msg.Payload()), msg.Qos(), msg.Retained()}
			handle(event)
			if forwarder != nil {
				if err := forwarder.send(ctx, event); err != nil {
					return err
				}
			}
			msg.Ack()
		}
	}
	return context.Cause(ctx)
}

type eventForwarder struct {
	broker brokerSettings
	id     string
	client mqtt.Client
}

func (f *eventForwarder) close() {
	if f.client != nil {
		f.client.Disconnect(250)
		f.client = nil
	}
}

func (f *eventForwarder) send(ctx context.Context, event mqttEvent) error {
	for ctx.Err() == nil {
		err := f.publish(ctx, event)
		if err == nil {
			return nil
		}
		if ctx.Err() == nil {
			slog.Warn("could not forward MQTT event; retrying in 5s", "error", err)
		}
		if !waitEventRetry(ctx) {
			break
		}
	}
	return context.Cause(ctx)
}

func (f *eventForwarder) publish(ctx context.Context, event mqttEvent) error {
	if f.client == nil {
		candidate := mqtt.NewClient(clientOptions(f.broker, f.id))
		token := candidate.Connect()
		token.Wait()
		if err := token.Error(); err != nil {
			return err
		}
		f.client = candidate
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	err := waitMQTT(ctx, f.client.Publish(event.Topic, event.QoS, event.Retained, event.Payload))
	if err != nil {
		f.close()
	}
	return err
}

func waitEventRetry(ctx context.Context) bool {
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
