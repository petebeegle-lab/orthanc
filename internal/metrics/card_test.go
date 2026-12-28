package metrics_test

import (
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/metrics"
)

func hasLines(t *testing.T, got string, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !strings.Contains(got, line+"\n") {
			t.Errorf("missing %q in:\n%s", line, got)
		}
	}
}

func TestRecorderCountsACardWithItsRunsByPhase(t *testing.T) {
	m := metrics.NewRecorder()
	m.CardFinished(metrics.Card{Result: "merged", Model: "opus", Tier: "small", Phases: []metrics.CardPhase{
		{Name: "planning", Runs: 1, Time: 4 * time.Minute, Usage: agentrun.Usage{InputTokens: 10, OutputTokens: 20, CacheReadTokens: 30, CacheCreationTokens: 40, CostUSD: 0.25}},
		{Name: "retry", Runs: 2, Time: time.Minute, Usage: agentrun.Usage{InputTokens: 1, CostUSD: 0.5}},
	}})
	m.CardFinished(metrics.Card{Result: "closed", Model: "opus", Tier: "small", Phases: []metrics.CardPhase{{Name: "building", Runs: 1, NoUsage: 1}}})
	got, _ := scrape(t, m.Registry)
	hasLines(t, got,
		`orthanc_cards_total{result="merged",model="opus",tier="small",usage="complete"} 1`,
		`orthanc_cards_total{result="closed",model="opus",tier="small",usage="partial"} 1`,
		`orthanc_card_runs_total{result="merged",model="opus",tier="small",usage="complete",phase="planning"} 1`,
		`orthanc_card_runs_total{result="merged",model="opus",tier="small",usage="complete",phase="retry"} 2`,
		`orthanc_card_runs_total{result="closed",model="opus",tier="small",usage="partial",phase="building"} 1`,
		`orthanc_card_run_seconds_total{result="merged",model="opus",tier="small",usage="complete",phase="planning"} 240`,
		`orthanc_card_cost_usd_total{result="merged",model="opus",tier="small",usage="complete",phase="retry"} 0.5`,
		`orthanc_card_tokens_total{result="merged",model="opus",tier="small",usage="complete",phase="planning",kind="input"} 10`,
		`orthanc_card_tokens_total{result="merged",model="opus",tier="small",usage="complete",phase="planning",kind="output"} 20`,
		`orthanc_card_tokens_total{result="merged",model="opus",tier="small",usage="complete",phase="planning",kind="cache_read"} 30`,
		`orthanc_card_tokens_total{result="merged",model="opus",tier="small",usage="complete",phase="planning",kind="cache_creation"} 40`,
	)
}

func TestTheCardSeriesOfAModelStartAtZeroAndStayAsTheyAre(t *testing.T) {
	m := metrics.NewRecorder()
	m.ExpectCards("opus", "small")
	got, _ := scrape(t, m.Registry)
	hasLines(t, got,
		`orthanc_cards_total{result="merged",model="opus",tier="small",usage="complete"} 0`,
		`orthanc_cards_total{result="closed",model="opus",tier="small",usage="partial"} 0`,
		`orthanc_card_runs_total{result="merged",model="opus",tier="small",usage="complete",phase="rebuild"} 0`,
		`orthanc_card_run_seconds_total{result="merged",model="opus",tier="small",usage="complete",phase="refining"} 0`,
		`orthanc_card_cost_usd_total{result="merged",model="opus",tier="small",usage="complete",phase="building"} 0`,
		`orthanc_card_tokens_total{result="merged",model="opus",tier="small",usage="complete",phase="planning",kind="cache_read"} 0`,
	)
	m.CardFinished(metrics.Card{Result: "merged", Model: "opus", Tier: "small"})
	m.ExpectCards("opus", "small")
	got, _ = scrape(t, m.Registry)
	hasLines(t, got, `orthanc_cards_total{result="merged",model="opus",tier="small",usage="complete"} 1`)
}
