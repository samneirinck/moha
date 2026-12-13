package moha

import (
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"testing"
)

func TestRunCLIServiceDispatch(t *testing.T) {
	t.Setenv("MOHA_DEVICE_ID", "invalid!")
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"default", nil, "MOHA_DEVICE_ID must be"},
		{"serve", []string{"serve"}, "MOHA_DEVICE_ID must be"},
		{"unexpected argument", []string{"serve", "extra"}, "usage: moha serve"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := RunCLI(t.Context(), tc.args, io.Discard, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("RunCLI(%v) = %v; want error containing %q", tc.args, err, tc.want)
			}
		})
	}
}

func TestParseCLICommand(t *testing.T) {
	for _, tc := range []struct {
		args []string
		ok   bool
	}{
		{[]string{"get"}, true},
		{[]string{"properties", "3.1"}, true},
		{[]string{"get", "audio-diagnostics"}, true},
		{[]string{"action", "find-robot"}, true},
		{[]string{"action", "find-robot", "7/1"}, false},
		{[]string{"action", "play-test-sound"}, true},
		{[]string{"action", "play-test-sound", "684"}, false},
		{[]string{"action", "7/2"}, false},
		{[]string{"action"}, false},
		{[]string{"set", "volume", "35"}, false},
	} {
		cmd, err := parseCLICommand(tc.args)
		if (err == nil) != tc.ok || (cmd != nil) != tc.ok {
			t.Errorf("parseCLICommand(%v): command present=%t, err=%v", tc.args, cmd != nil, err)
		}
	}
}

func TestCheckActionResult(t *testing.T) {
	for result, ok := range map[string]bool{`{"code":0}`: true, `{"code":-1}`: false, `{}`: false, `null`: false} {
		if err := checkActionResult(json.RawMessage(result)); (err == nil) != ok {
			t.Errorf("checkActionResult(%s) = %v", result, err)
		}
	}
}

func TestCheckPropertyResults(t *testing.T) {
	for result, ok := range map[string]bool{
		`[{"code":0},{"code":0}]`: true, `[{"code":0},{"code":-1}]`: false,
		`[{"code":0},{}]`: false, `[{"code":0}]`: false, `null`: false,
	} {
		if err := checkPropertyResults(json.RawMessage(result), 2); (err == nil) != ok {
			t.Errorf("checkPropertyResults(%s, 2) = %v", result, err)
		}
	}
}

func TestParsePropertyKeys(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want []propertyKey
	}{
		{"default", nil, []propertyKey{{2, 1}, {2, 2}, {3, 1}, {3, 2}, {4, 7}}},
		{"selected", []string{"3.1", "28.47"}, []propertyKey{{3, 1}, {28, 47}}},
		{"audio diagnostics", []string{"audio-diagnostics"}, []propertyKey{{2, 1}, {2, 2}, {5, 1}, {5, 4}, {7, 1}, {7, 2}, {7, 3}, {8, 1}, {28, 16}}},
		{"bad format", []string{"2/1"}, nil},
		{"zero", []string{"2.0"}, nil},
		{"out of range", []string{"2.65536"}, nil},
		{"too many", make([]string, 13), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parsePropertyKeys(tc.args)
			if (err != nil) != (tc.want == nil) || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parsePropertyKeys(%v) = %v, %v; want %v", tc.args, got, err, tc.want)
			}
		})
	}
}
