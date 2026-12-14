package moha

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	randv2 "math/rand/v2"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"moha/internal/broker"
)

const movaCommandTimeout = 8 * time.Second

type movaEnvelope[T any] struct {
	MID     int64  `json:"mid"`
	RobotID string `json:"did"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	From    string `json:"from"`
	Params  T      `json:"params"`
}

type movaReply struct {
	ID   int `json:"id"`
	Data struct {
		Result json.RawMessage `json:"result"`
	} `json:"data"`
}

// callMOVA sends one non-retained request and waits for the matching robot reply.
// It does not retry if the outcome is unknown.
func callMOVA[T any](ctx context.Context, cfg config, method string, params T) (json.RawMessage, error) {
	robotID := cfg.RobotID
	if !robotIDPattern.MatchString(robotID) {
		return nil, errors.New("command requires a numeric robot ID")
	}
	connection, err := cfg.broker()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	// Give each one-shot request its own MQTT identity so it cannot take over the service session.
	opts := connection.ClientOptions("moha-cli-" + rand.Text()[:14]).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) { cancel(err) })
	client := mqtt.NewClient(opts)
	defer client.Disconnect(250)
	if err := broker.Wait(ctx, client.Connect()); err != nil {
		return nil, fmt.Errorf("connect to MQTT broker: %w", err)
	}

	id := randv2.IntN(1<<30) + 1
	prefix := "/recv/" + robotID + "/"
	filter := prefix + "#"
	replies := make(chan movaReply, 1)
	sub := client.Subscribe(filter, 1, func(_ mqtt.Client, msg mqtt.Message) {
		if msg.Retained() || !strings.HasPrefix(msg.Topic(), prefix) || len(msg.Payload()) > 256<<10 {
			return
		}
		var reply movaReply
		if json.Unmarshal(msg.Payload(), &reply) == nil && reply.ID == id {
			select {
			case replies <- reply:
			default:
			}
		}
	})
	if err := broker.Wait(ctx, sub); err != nil {
		return nil, fmt.Errorf("subscribe for MOVA replies: %w", err)
	}
	token, ok := sub.(*mqtt.SubscribeToken)
	if !ok {
		return nil, errors.New("missing MOVA reply subscription result")
	}
	if qos, granted := token.Result()[filter]; !granted || qos > 2 {
		return nil, errors.New("broker rejected MOVA reply subscription")
	}

	payload, err := json.Marshal(movaEnvelope[T]{time.Now().UnixMilli(), robotID, id, method, "userIot", params})
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, context.Cause(ctx)
	}
	if err := publish(ctx, client, publication{"/ctrl/" + robotID + "/", string(payload), false}); err != nil {
		return nil, fmt.Errorf("no confirmation of delivery for %s: %w", method, err)
	}
	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("no confirmation from robot %s: %w", robotID, context.Cause(ctx))
	case reply := <-replies:
		return reply.Data.Result, nil
	}
}
