package metrics_test

import (
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/docscheck"
	"github.com/petebeegle-lab/orthanc/internal/metrics"
)

const metricsPage = "../../docs/metrics.md"

func TestEveryMetricIsDocumented(t *testing.T) {
	names := metrics.NewRecorder().Names()
	if len(names) < 13 {
		t.Fatalf("only %d metrics: %v", len(names), names)
	}
	docscheck.Missing(t, metricsPage, names)
	docscheck.Missing(t, metricsPage, metrics.Phases)
}

func TestMetricCheckReportsAnUndocumentedMetric(t *testing.T) {
	got := docscheck.FindMissing(metricsPage, append(metrics.NewRecorder().Names(), "orthanc_nonesuch"))
	if len(got) != 1 || got[0] != "orthanc_nonesuch" {
		t.Errorf("missing = %v, want only orthanc_nonesuch", got)
	}
}
