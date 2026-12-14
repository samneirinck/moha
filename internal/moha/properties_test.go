package moha

import (
	"encoding/json"
	"testing"
)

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

func TestRobotPropertyReadAndChangeValidation(t *testing.T) {
	for _, tc := range []struct {
		name, raw    string
		read, change bool
	}{
		{"omitted robot", `{"code":0}`, true, true},
		{"numeric robot ID", `{"did":123,"code":0}`, true, true},
		{"string robot ID", `{"did":"123","code":0}`, true, true},
		{"wrong robot", `{"did":456,"code":0}`, false, false},
		{"failed property", `{"did":"123","code":-1}`, false, false},
		{"omitted code", `{"did":"123"}`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var value robotPropertyValue
			if err := json.Unmarshal([]byte(tc.raw), &value); err != nil {
				t.Fatal(err)
			}
			if got := value.isReadSuccessFor("123"); got != tc.read {
				t.Errorf("read success = %v; want %v", got, tc.read)
			}
			if got := value.isChangeFor("123"); got != tc.change {
				t.Errorf("valid change = %v; want %v", got, tc.change)
			}
		})
	}
}
