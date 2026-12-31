package metrics_test

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/metrics"
)

func scrape(t *testing.T, r *metrics.Registry) (string, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	return rec.Body.String(), rec.Header().Get("Content-Type")
}

func TestExpositionFormat(t *testing.T) {
	r := metrics.NewRegistry()
	c := r.Counter("things_total", "Things, with a\nnewline and a \\ slash.", "kind", "who")
	c.Add(2, "b", "x")
	c.Add(1, "a", "y")
	c.Add(0.5, "a", "y")
	c.Add(1, "q", `say "hi"\`+"\nnow")
	h := r.Histogram("wait_seconds", "Waiting.", []float64{1, 10}, "kind")
	h.Observe(0.5, "a")
	h.Observe(5, "a")
	h.Observe(50, "a")
	h.Observe(10, "b")

	got, ct := scrape(t, r)
	if ct != "text/plain; version=0.0.4; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	want, err := os.ReadFile("testdata/exposition.golden")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("exposition mismatch.\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestAnEmptyRegistryServesNothingButStillAnswers(t *testing.T) {
	got, _ := scrape(t, metrics.NewRegistry())
	if got != "" {
		t.Errorf("body = %q", got)
	}
}

func TestRecorderFillsTheRunMetrics(t *testing.T) {
	rec := metrics.NewRecorder()
	rec.RunFinished(lane.Planning, "plan", "claude-opus-5-5", "", 3*time.Minute, &agentrun.Usage{InputTokens: 10, OutputTokens: 20, CacheReadTokens: 30, CacheCreationTokens: 40, CostUSD: 0.25})
	rec.RunFinished(lane.Building, "failed", "", "", time.Minute, nil)
	rec.RunFinished(lane.Building, "summary", "sonnet", "small", 2*time.Minute, &agentrun.Usage{InputTokens: 5, CostUSD: 0.5})
	rec.Queued(lane.Building, 30*time.Second)
	got, _ := scrape(t, rec.Registry)
	for _, line := range []string{
		`orthanc_runs_total{lane="planning",tier="",outcome="plan"} 1`,
		`orthanc_runs_total{lane="building",tier="",outcome="failed"} 1`,
		`orthanc_runs_total{lane="building",tier="small",outcome="summary"} 1`,
		`orthanc_run_duration_seconds_sum{lane="building",tier="small",outcome="summary"} 120`,
		`orthanc_run_tokens_total{lane="building",tier="small",model="sonnet",kind="input"} 5`,
		`orthanc_run_cost_usd_total{lane="building",tier="small",model="sonnet"} 0.5`,
		`orthanc_run_duration_seconds_count{lane="planning",tier="",outcome="plan"} 1`,
		`orthanc_run_duration_seconds_sum{lane="planning",tier="",outcome="plan"} 180`,
		`orthanc_run_queue_seconds_count{lane="building"} 1`,
		`orthanc_run_tokens_total{lane="planning",tier="",model="claude-opus-5-5",kind="input"} 10`,
		`orthanc_run_tokens_total{lane="planning",tier="",model="claude-opus-5-5",kind="output"} 20`,
		`orthanc_run_tokens_total{lane="planning",tier="",model="claude-opus-5-5",kind="cache_read"} 30`,
		`orthanc_run_tokens_total{lane="planning",tier="",model="claude-opus-5-5",kind="cache_creation"} 40`,
		`orthanc_run_cost_usd_total{lane="planning",tier="",model="claude-opus-5-5"} 0.25`,
	} {
		if !strings.Contains(got, line+"\n") {
			t.Errorf("missing %q in:\n%s", line, got)
		}
	}
	if strings.Contains(got, `lane="building",tier="",model`) {
		t.Errorf("a run with no usage recorded tokens:\n%s", got)
	}
}

func TestGaugeIsSetNotAdded(t *testing.T) {
	r := metrics.NewRegistry()
	g := r.Gauge("thing_valid", "Whether the thing is valid.", "repo")
	g.Set(1, "o/b")
	g.Set(1, "o/a")
	g.Set(0, "o/a")
	got, _ := scrape(t, r)
	want := "# HELP thing_valid Whether the thing is valid.\n# TYPE thing_valid gauge\nthing_valid{repo=\"o/a\"} 0\nthing_valid{repo=\"o/b\"} 1\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRecorderReportsRepoConfigValidity(t *testing.T) {
	m := metrics.NewRecorder()
	m.RepoConfigValid("o/r", false)
	got, _ := scrape(t, m.Registry)
	if !strings.Contains(got, "orthanc_repo_config_valid{repo=\"o/r\"} 0\n") {
		t.Errorf("no gauge in:\n%s", got)
	}
	m.RepoConfigValid("o/r", true)
	got, _ = scrape(t, m.Registry)
	if !strings.Contains(got, "orthanc_repo_config_valid{repo=\"o/r\"} 1\n") {
		t.Errorf("gauge did not change in:\n%s", got)
	}
}

func TestRecorderReportsTheActiveRunsAndDropsTheOnesThatEnded(t *testing.T) {
	m := metrics.NewRecorder()
	start := time.Unix(1_800_000_000, 0)
	planning := metrics.ActiveRun{Repo: "o/r", Issue: 7, Lane: lane.Planning, Job: "orthanc-7-aa", Started: start, Deadline: start.Add(45 * time.Minute)}
	refining := metrics.ActiveRun{Repo: "o/r", Issue: 9, Lane: lane.Refining, Job: "orthanc-9-bb", Started: start}

	m.ActiveRuns([]metrics.ActiveRun{planning, refining})
	got, _ := scrape(t, m.Registry)
	for _, line := range []string{
		`orthanc_run_start_timestamp_seconds{repo="o/r",issue="7",lane="planning",job_name="orthanc-7-aa"} 1.8e+09`,
		`orthanc_run_deadline_timestamp_seconds{repo="o/r",issue="7",lane="planning",job_name="orthanc-7-aa"} 1.8000027e+09`,
		`orthanc_run_start_timestamp_seconds{repo="o/r",issue="9",lane="refining",job_name="orthanc-9-bb"} 1.8e+09`,
	} {
		if !strings.Contains(got, line+"\n") {
			t.Errorf("missing %q in:\n%s", line, got)
		}
	}
	if strings.Contains(got, `orthanc_run_deadline_timestamp_seconds{repo="o/r",issue="9"`) {
		t.Errorf("a run with no time limit has a deadline:\n%s", got)
	}

	m.ActiveRuns([]metrics.ActiveRun{refining})
	if got, _ = scrape(t, m.Registry); strings.Contains(got, "orthanc-7-aa") || !strings.Contains(got, "orthanc-9-bb") {
		t.Errorf("want only the run that is still going:\n%s", got)
	}

	m.ActiveRuns(nil)
	if got, _ = scrape(t, m.Registry); got != "" {
		t.Errorf("want nothing once every run has ended:\n%s", got)
	}
}
