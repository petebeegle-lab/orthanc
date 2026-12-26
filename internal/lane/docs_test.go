package lane_test

import (
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/docscheck"
	"github.com/petebeegle-lab/orthanc/internal/lane"
)

func names() []string {
	var out []string
	for _, l := range lane.Default() {
		out = append(out, string(l))
	}
	return out
}

func TestEveryLaneIsDocumented(t *testing.T) {
	docscheck.Missing(t, "../../docs/lanes.md", names())
}

func TestLaneCheckReportsAnUndocumentedLane(t *testing.T) {
	got := docscheck.FindMissing("../../docs/lanes.md", append(names(), "Limbo"))
	if len(got) != 1 || got[0] != "Limbo" {
		t.Errorf("missing = %v, want only Limbo", got)
	}
}
