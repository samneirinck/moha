package robotmap

import (
	"fmt"
	"slices"
	"testing"
)

func TestTrailUsesFrameSequenceAndDoesNotBridgeGaps(t *testing.T) {
	decode := func(floor int, seq uint16, stamp int, path string) LiveMap {
		t.Helper()
		tail := fmt.Sprintf(`{"curid":%d,"timestamp_ms":%d,"tr":%q}`, floor, stamp, path)
		frame, err := DecodeLiveMap(frameFixtureWithSequence(t, 'P', 44, seq, 0, 0, nil, tail))
		if err != nil {
			t.Fatal(err)
		}
		return frame
	}
	var trail Trail
	first := trail.Observe(decode(9, 2, 100, "W50,50L50,0"))
	secondFrame := decode(9, 3, 110, "l150,50L50,0")
	second := trail.Observe(secondFrame)
	if len(second.paths) != 1 || !slices.Equal(second.paths[0], []mapPoint{{50, 50}, {100, 50}, {150, 50}, {200, 50}}) {
		t.Fatalf("consecutive continuation did not join: %v", second.paths)
	}
	if len(first.paths[0]) != 2 {
		t.Fatal("previous snapshot was mutated")
	}
	if got := trail.Observe(secondFrame); !got.Equal(second) {
		t.Fatal("duplicate grew the trail")
	}
	if got := trail.Observe(decode(9, 1, 90, "l10,10L50,0")); !got.Equal(second) {
		t.Fatal("older frame changed the trail")
	}
	third := trail.Observe(decode(9, 5, 120, "l225,50L50,0"))
	if len(third.paths) != 2 || len(third.paths[0]) != 4 {
		t.Fatalf("missing frame was bridged: %v", third.paths)
	}
	fourth := trail.Observe(decode(9, 6, 125, "l1500,50L50,0"))
	if len(fourth.paths) != 3 {
		t.Fatal("implausible jump was bridged")
	}
	if got := trail.Observe(decode(9, 7, 130, "")); !got.Equal(fourth) {
		t.Fatal("pose-only frame dropped the buffered trail")
	}
	newFloor := trail.Observe(decode(8, 8, 140, "l0,0L50,0"))
	if len(newFloor.paths) != 1 || newFloor.paths[0][0] != (mapPoint{}) {
		t.Fatal("floor switch kept the old trail")
	}
}

func TestTrailCapsPointsAndRuns(t *testing.T) {
	path := make([]mapPoint, maxTrailPoints+50)
	for i := range path {
		path[i] = mapPoint{i, 0}
	}
	var trail Trail
	got := trail.Observe(LiveMap{paths: [][]mapPoint{path}})
	if len(got.paths) != 1 || len(got.paths[0]) != maxTrailPoints || got.paths[0][0].x != 50 {
		t.Fatal("expected to keep only the newest points")
	}
	runs := make([][]mapPoint, maxTrailRuns+5)
	for i := range runs {
		runs[i] = []mapPoint{{i, 0}, {i, 1}}
	}
	got = trail.Observe(LiveMap{paths: runs})
	if len(got.paths) != maxTrailRuns || got.paths[0][0].x != 5 {
		t.Fatal("expected to keep only the newest runs")
	}
}
