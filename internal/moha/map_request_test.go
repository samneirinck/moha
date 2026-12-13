package moha

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestPollMapUsesFirstRobotTime(t *testing.T) {
	var times []int64
	replies := []json.RawMessage{
		json.RawMessage(`{"code":0,"out":[{"piid":1,"value":""},{"piid":3,"value":""},{"piid":5,"value":1797028915238}]}`),
		json.RawMessage(`{"code":0,"out":[{"piid":5,"value":1797028920000}]}`),
		json.RawMessage(`{"code":0,"out":[{"piid":3,"value":"ali_dreame//123/0"}]}`),
	}
	result, err := pollMap(t.Context(), 0, func(_ context.Context, stamp int64) (json.RawMessage, error) {
		times = append(times, stamp)
		return replies[len(times)-1], nil
	})
	if err != nil || string(result) != string(replies[2]) || !slices.Equal(times, []int64{0, 1797028915238, 1797028915238}) {
		t.Fatalf("times=%v reply=%s err=%v", times, result, err)
	}
}

func TestPollMapStops(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		attempts    int
		wantErr     bool
	}{
		{"ready", `{"code":0,"out":[{"piid":1,"value":"map"}]}`, 1, false},
		{"exhausted", `{"code":0,"out":[{"piid":5,"value":"1797028915238"}]}`, mapPollLimit + 1, true},
		{"rejected", `{"code":-1}`, 1, true},
		{"no timestamp", `{"code":0,"out":[{"piid":5,"value":"bad"}]}`, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			count := 0
			got, err := pollMap(t.Context(), 0, func(_ context.Context, _ int64) (json.RawMessage, error) {
				count++
				return json.RawMessage(tc.reply), nil
			})
			if (err != nil) != tc.wantErr || count != tc.attempts || string(got) != tc.reply {
				t.Fatalf("attempts=%d reply=%s err=%v", count, got, err)
			}
		})
	}
}

func TestPollMapCancellationDuringWait(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	_, err := pollMap(ctx, time.Hour, func(_ context.Context, _ int64) (json.RawMessage, error) {
		calls++
		cancel()
		return json.RawMessage(`{"code":0,"out":[{"piid":5,"value":1797028915238}]}`), nil
	})
	if calls != 1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}
