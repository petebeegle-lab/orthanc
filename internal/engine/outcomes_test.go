package engine_test

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/docscheck"
	"github.com/petebeegle-lab/orthanc/internal/engine"
)

// The chart ships the list so that someone else's dashboard can check that it
// counts every outcome. fakeMetrics holds the engine to the same list.
func TestTheChartListsEveryOutcome(t *testing.T) {
	data, err := os.ReadFile("../../charts/orthanc/outcomes.json")
	if err != nil {
		t.Fatal(err)
	}
	var shipped []string
	if err := json.Unmarshal(data, &shipped); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(shipped, engine.Outcomes) {
		t.Errorf("charts/orthanc/outcomes.json = %q, want engine.Outcomes: %q", shipped, engine.Outcomes)
	}
}

func TestEveryOutcomeIsDocumented(t *testing.T) {
	docscheck.Missing(t, "../../docs/metrics.md", engine.Outcomes)
}
