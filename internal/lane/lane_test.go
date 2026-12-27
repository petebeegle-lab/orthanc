package lane_test

import (
	"slices"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/lane"
)

func TestDefaultPipelineOrderAndOwners(t *testing.T) {
	want := []struct {
		name  lane.Lane
		agent bool
	}{
		{lane.Backlog, false},
		{lane.Refining, true},
		{lane.Ready, false},
		{lane.Planning, true},
		{lane.PlanReview, false},
		{lane.Building, true},
		{lane.PRReview, false},
		{lane.Blocked, false},
		{lane.Done, false},
	}
	got := lane.Default()
	if len(got) != len(want) {
		t.Fatalf("Default() has %d lanes, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i] != w.name {
			t.Errorf("lane %d = %q, want %q", i, got[i], w.name)
		}
		if got[i].IsAgent() != w.agent {
			t.Errorf("%q IsAgent() = %v, want %v", got[i], got[i].IsAgent(), w.agent)
		}
	}
}

func TestLaneNamesAreTheBoardStatusOptions(t *testing.T) {
	if lane.PlanReview != "Plan Review" || lane.PRReview != "PR Review" {
		t.Errorf("lane names must match the board's Status options exactly")
	}
}

func TestRetroIsARunTypeAndNotABoardLane(t *testing.T) {
	if lane.Retro.IsAgent() || slices.Contains(lane.Default(), lane.Retro) {
		t.Errorf("Retro must be neither an agent lane nor a Status option")
	}
}
