package metrics

import (
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/tier"
)

// Card is what all the runs of a finished card used together.
type Card struct {
	Result string // merged or closed
	Model  string // the model that built it, or Mixed, None or Unknown
	Tier   string // the build tier its plan chose, or Mixed, None or Unknown
	// Raised is the highest tier that a retry raised a build to, or empty. It isn't
	// a label.
	Raised tier.Tier
	Phases []CardPhase
}

// CardPhase is what a card's runs of one kind used together.
type CardPhase struct {
	Name    string
	Runs    int
	NoTime  int // how many of Runs took an unknown time, which Time leaves out
	NoUsage int // how many of Runs have unknown usage, which Usage leaves out
	Time    time.Duration
	Usage   agentrun.Usage
}

// The phases of a card's runs, in the order they are reported.
const (
	Refining = "refining"
	Planning = "planning"
	Building = "building"
	Retry    = "retry"
	Rebuild  = "rebuild"
)

// Phases is every phase, in order.
var Phases = []string{Refining, Planning, Building, Retry, Rebuild}

// The results of a card.
const (
	Merged = "merged"
	Closed = "closed"
)

// What Card.Model and Card.Tier hold when they aren't the name of one.
const (
	Mixed   = "mixed"   // builds with several
	None    = "none"    // never built
	Unknown = "unknown" // a build's isn't known
)

// Total adds up the card's phases.
func (c Card) Total() CardPhase {
	var t CardPhase
	for _, p := range c.Phases {
		t.Add(p)
	}
	return t
}

// Add adds the runs of q to p.
func (p *CardPhase) Add(q CardPhase) {
	p.Runs += q.Runs
	p.NoTime += q.NoTime
	p.NoUsage += q.NoUsage
	p.Time += q.Time
	p.Usage.InputTokens += q.Usage.InputTokens
	p.Usage.OutputTokens += q.Usage.OutputTokens
	p.Usage.CacheReadTokens += q.Usage.CacheReadTokens
	p.Usage.CacheCreationTokens += q.Usage.CacheCreationTokens
	p.Usage.CostUSD += q.Usage.CostUSD
}

type cardCounters struct {
	cards, runs, seconds, cost, tokens *Counter
}

func newCardCounters(r *Registry) cardCounters {
	labels := func(extra ...string) []string { return append([]string{"result", "model", "tier", "usage"}, extra...) }
	return cardCounters{
		cards:   r.Counter("orthanc_cards_total", "Cards whose issue has closed, by result, the model that built them and the build tier their plan chose.", labels()...),
		runs:    r.Counter("orthanc_card_runs_total", "Runs of closed cards, by phase.", labels("phase")...),
		seconds: r.Counter("orthanc_card_run_seconds_total", "How long the runs of closed cards took, in seconds.", labels("phase")...),
		cost:    r.Counter("orthanc_card_cost_usd_total", "Claude Code's estimate of what closed cards cost at API prices, in USD. Not money spent on a subscription.", labels("phase")...),
		tokens:  r.Counter("orthanc_card_tokens_total", "Tokens Claude reported for the runs of closed cards; kind is input, output, cache_read or cache_creation.", labels("phase", "kind")...),
	}
}

func (cc cardCounters) add(cards float64, result, model, buildTier, usage string, phases []CardPhase) {
	cc.cards.Add(cards, result, model, buildTier, usage)
	for _, p := range phases {
		cc.runs.Add(float64(p.Runs), result, model, buildTier, usage, p.Name)
		cc.seconds.Add(p.Time.Seconds(), result, model, buildTier, usage, p.Name)
		cc.cost.Add(p.Usage.CostUSD, result, model, buildTier, usage, p.Name)
		for kind, n := range tokensByKind(p.Usage) {
			cc.tokens.Add(float64(n), result, model, buildTier, usage, p.Name, kind)
		}
	}
}

// CardFinished counts one card. Its usage is partial if any run's is unknown.
func (m *Recorder) CardFinished(c Card) {
	usage := "complete"
	if c.Total().NoUsage > 0 {
		usage = "partial"
	}
	m.card.add(1, c.Result, c.Model, c.Tier, usage, c.Phases)
}

// ExpectCards makes the series exist for cards built by model whose plan chose
// buildTier, at zero until one is counted. Prometheus's increase misses the first card of a series that
// begins at 1.
func (m *Recorder) ExpectCards(model, buildTier string) {
	var phases []CardPhase
	for _, name := range Phases {
		phases = append(phases, CardPhase{Name: name})
	}
	for _, result := range []string{Merged, Closed} {
		for _, usage := range []string{"complete", "partial"} {
			m.card.add(0, result, model, buildTier, usage, phases)
		}
	}
}

func tokensByKind(u agentrun.Usage) map[string]int64 {
	return map[string]int64{"input": u.InputTokens, "output": u.OutputTokens, "cache_read": u.CacheReadTokens, "cache_creation": u.CacheCreationTokens}
}
