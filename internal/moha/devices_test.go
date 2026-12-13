package moha

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRobotRegistry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json.devices.json")
	const endpoint = "tcp://broker:1883"
	r, err := loadRobotRegistry(path, endpoint)
	if err != nil || len(r.robots) != 0 {
		t.Fatalf("initial load: %+v, %v", r, err)
	}
	r.robots["999"] = robotIdentity{robotID: "999"} // configured seed without a confirmed model
	vacuum := robotIdentity{robotID: "123", model: "mova.vacuum.r2582a", kind: "vacuum", firmware: "4.3.9"}
	mower := robotIdentity{robotID: "456", model: "mova.mower.g2529b", kind: "mower"}
	for _, robot := range []robotIdentity{vacuum, mower} {
		if err := r.remember(robot); err != nil {
			t.Fatal(err)
		}
	}
	encoded, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const registryJSON = `{"broker":"tcp://broker:1883","devices":[{"did":"123","model":"mova.vacuum.r2582a","firmware":"4.3.9"},{"did":"456","model":"mova.mower.g2529b"}]}`
	if strings.TrimSpace(string(encoded)) != registryJSON {
		t.Fatalf("registry file format changed: %s", encoded)
	}
	restored, err := loadRobotRegistry(path, endpoint)
	if err != nil || len(restored.robots) != 2 || restored.robots["123"] != vacuum || restored.robots["456"] != mower {
		t.Fatalf("restored registry: %+v, %v", restored, err)
	}
	other, err := loadRobotRegistry(path, "tcp://other:1883")
	if err != nil || len(other.robots) != 0 {
		t.Fatalf("loaded identities from a different broker: %+v, %v", other, err)
	}
	if err := os.WriteFile(path, []byte("{bad json"), 0600); err != nil {
		t.Fatal(err)
	}
	broken, err := loadRobotRegistry(path, endpoint)
	if err == nil || len(broken.robots) != 0 {
		t.Fatalf("malformed registry: %+v, %v", broken, err)
	}
}
