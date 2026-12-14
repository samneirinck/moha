package broker

import (
	"context"
	"errors"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// ClientOptions builds MQTT options for the given client identity.
func (s Settings) ClientOptions(clientID string) *mqtt.ClientOptions {
	return mqtt.NewClientOptions().
		AddBroker(s.endpoint).
		SetClientID(clientID).
		SetUsername(s.username).
		SetPassword(s.password).
		SetTLSConfig(s.tlsConfig.Clone()).
		SetProtocolVersion(4). // MQTT 3.1.1
		SetAutoReconnect(false).
		SetConnectTimeout(3 * time.Second).
		SetWriteTimeout(3 * time.Second).
		SetKeepAlive(15 * time.Second).
		SetPingTimeout(5 * time.Second)
}

const operationTimeout = 3 * time.Second

// Wait waits for a broker operation, context cancellation, or the operation timeout.
func Wait(ctx context.Context, token mqtt.Token) error {
	timer := time.NewTimer(operationTimeout)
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
