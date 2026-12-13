package moha

import (
	"path"
	"strings"
	"testing"
)

func TestPendingFeaturesStayOutOfDiscovery(t *testing.T) {
	for model, features := range pendingFeatures {
		t.Run(model, func(t *testing.T) {
			robot := robotIdentity{robotID: "123", model: model, kind: robotKindFromModel(model)}
			if robot.kind == "" {
				t.Fatal("invalid model")
			}
			pending := make(map[string]bool)
			for _, f := range features {
				if f.key == "" || f.reference == "" || pending[f.key] {
					t.Errorf("incomplete or duplicate stub: %+v", f)
				}
				pending[f.key] = true
			}
			for _, msg := range homeAssistantDiscovery(robot, "availability", true) {
				if topic, ok := strings.CutSuffix(msg.topic, "/config"); ok {
					key := path.Base(topic)
					if pending[key] {
						t.Errorf("%s is advertised but still marked pending", key)
					}
				}
			}
		})
	}
}
