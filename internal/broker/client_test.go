package broker

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type testToken struct {
	mqtt.Token
	done chan struct{}
	err  error
}

func (t testToken) Done() <-chan struct{} { return t.done }
func (t testToken) Error() error          { return t.err }

func TestWaitReturnsTokenResult(t *testing.T) {
	failed := errors.New("broker refused operation")
	for _, want := range []error{nil, failed} {
		token := testToken{done: make(chan struct{}), err: want}
		close(token.done)
		if got := Wait(t.Context(), token); got != want {
			t.Errorf("Wait() = %v; want %v", got, want)
		}
	}
}

func TestWaitReturnsCancellationCause(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	want := errors.New("lost broker connection")
	cancel(want)
	if got := Wait(ctx, testToken{done: make(chan struct{})}); got != want {
		t.Errorf("Wait() = %v; want %v", got, want)
	}
}

func TestWaitBoundsUnfinishedOperation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		err := Wait(t.Context(), testToken{done: make(chan struct{})})
		if err == nil || time.Since(started) != operationTimeout {
			t.Fatalf("Wait() = %v after %v; want timeout after %v", err, time.Since(started), operationTimeout)
		}
	})
}

func TestClientOptionsKeepTLSSettingsIndependent(t *testing.T) {
	settings, err := New("mqtts://reader:p%40ss@broker", "")
	if err != nil {
		t.Fatal(err)
	}
	first := settings.ClientOptions("first")
	first.TLSConfig.ServerName = "override"
	second := settings.ClientOptions("second")
	if second.TLSConfig.ServerName != "" || second.ClientID != "second" || second.Username != "reader" || second.Password != "p@ss" {
		t.Fatal("client options did not preserve the broker settings")
	}
	if got := settings.Endpoint(); got != "ssl://broker:8883" {
		t.Errorf("Endpoint() = %q; want credential-free broker address", got)
	}
}
