package robotmap

import "testing"

func TestProjectMapPose(t *testing.T) {
	f := Frame{id: 9, width: 12, height: 8, gridMM: 50, left: -600, top: -400}
	p := Pose{MapID: 9, X: -450, Y: -300, Heading: 10, Valid: true}
	for _, tc := range []struct {
		rotation int
		point    [2]int
		heading  int
	}{
		{0, [2]int{15, 30}, 80}, {90, [2]int{30, 45}, 350}, {180, [2]int{45, 10}, 260}, {270, [2]int{10, 15}, 170},
	} {
		got, ok := projectMapPose(f, tc.rotation, p)
		if !ok || got.Points != tc.point || got.Meta["angle"] != tc.heading {
			t.Errorf("rotation %d: %+v (%t)", tc.rotation, got, ok)
		}
	}
	p.MapID = 8
	if _, ok := projectMapPose(f, 0, p); ok {
		t.Fatal("displayed pose from another map")
	}
	p.MapID, p.X = 9, 999
	if _, ok := projectMapPose(f, 0, p); ok {
		t.Fatal("displayed out-of-bounds pose")
	}
}
