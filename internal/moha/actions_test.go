package moha

import (
	"encoding/json"
	"testing"
	"time"
)

func TestCheckActionResult(t *testing.T) {
	for result, ok := range map[string]bool{`{"code":0}`: true, `{"code":-1}`: false, `{}`: false, `null`: false} {
		if err := checkActionResult(json.RawMessage(result)); (err == nil) != ok {
			t.Errorf("checkActionResult(%s) = %v", result, err)
		}
	}
}

func TestFindRobotRequestsSuppressOverlappingAndRapidPresses(t *testing.T) {
	requests := make(findRobotRequests)
	now := time.Now()
	first, ok := requests.begin("123", now)
	if !ok {
		t.Fatal("first press rejected")
	}
	if _, ok := requests.begin("123", now.Add(findRobotCooldown)); ok {
		t.Fatal("accepted a second request while the first was still running")
	}
	if _, ok := requests.begin("456", now); !ok {
		t.Fatal("one robot's request blocked another robot")
	}
	close(first)
	if _, ok := requests.begin("123", now.Add(findRobotCooldown-time.Millisecond)); ok {
		t.Fatal("accepted a press before cooldown elapsed")
	}
	if _, ok := requests.begin("123", now.Add(findRobotCooldown)); !ok {
		t.Fatal("rejected a press after the first request completed and cooldown elapsed")
	}
}
