package setup_test

import (
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/docscheck"
	"github.com/petebeegle-lab/orthanc/internal/setup"
)

func names() []string {
	var out []string
	for _, l := range setup.DesiredLabels() {
		out = append(out, l.Name)
	}
	return out
}

func TestEveryLabelIsDocumented(t *testing.T) {
	docscheck.Missing(t, "../../docs/labels.md", names())
}

func TestLabelCheckReportsAnUndocumentedLabel(t *testing.T) {
	got := docscheck.FindMissing("../../docs/labels.md", append(names(), "model:nobody"))
	if len(got) != 1 || got[0] != "model:nobody" {
		t.Errorf("missing = %v, want only model:nobody", got)
	}
}
