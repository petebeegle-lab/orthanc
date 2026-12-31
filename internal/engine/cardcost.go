package engine

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/controller"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/metrics"
	"github.com/petebeegle-lab/orthanc/internal/runner"
	"github.com/petebeegle-lab/orthanc/internal/tier"
)

// What a card cost is added up from markers on its issue: each run's start
// comment records the run, and how it ended. A run without a record still counts,
// as unknown, if it posted a result. See docs/decisions.md, "A card's
// total comes from its runs' start comments".

// launchMarker records a run on the comment that says it started. Comments from
// before runs were recorded hold only the ID.
type launchMarker struct {
	ID     string    `json:"id"`
	Lane   lane.Lane `json:"lane,omitempty"`
	Model  string    `json:"model,omitempty"`
	Branch string    `json:"branch,omitempty"`
	// Tier is what a build ran at, and PlanTier what its plan chose. Both are empty
	// for other runs, and for builds from before tiers.
	Tier     tier.Tier `json:"tier,omitempty"`
	PlanTier tier.Tier `json:"planTier,omitempty"`
	Ended    *runEnd   `json:"ended,omitempty"` // nil until the run's end is recorded

	// Not in the marker: when the run started, or if its start comment is missing,
	// when the first comment about it was posted.
	at       time.Time
	recorded bool // whether it was found by its start comment
}

// runEnd is how a run ended. Its outcome is one of orthanc_runs_total's.
type runEnd struct {
	Outcome string          `json:"outcome"`
	Seconds int64           `json:"seconds"`
	Pushed  bool            `json:"pushed,omitempty"`
	Limit   int64           `json:"limit,omitempty"` // the time limit it had, in seconds
	Saved   bool            `json:"saved,omitempty"` // the last commit it pushed is agentrun.UnfinishedSubject
	Why     string          `json:"why,omitempty"`   // for a failed run; see whyFailed
	Usage   *agentrun.Usage `json:"usage,omitempty"` // nil when it isn't known
}

// decodeLast reads into v the marker that c ends with, and reports whether it is
// orthanc's and of this kind. Only a comment's last marker is sure to be
// orthanc's own: the agent's text above it can quote one.
func (e *Engine) decodeLast(c gh.Comment, kind string, v any) bool {
	i := strings.LastIndex(c.Body, "<!-- orthanc:")
	if i < 0 || !e.isSelf(c.Author) {
		return false
	}
	ok, err := marker.Decode(c.Body[i:], kind, v)
	return ok && err == nil
}

// recordEnd adds how run ended to its start comment, once. A run without that
// comment gets a new one.
func (e *Engine) recordEnd(ctx context.Context, run *runner.State, cancelled bool) error {
	comments, err := e.GitHub.Comments(ctx, run.Repo, run.Issue)
	if err != nil {
		return err
	}
	m := launchMarker{ID: run.ID, Lane: run.Lane, Model: run.Model, Branch: run.Branch, Tier: run.Tier, PlanTier: run.PlanTier, Ended: e.endOf(run, cancelled)}
	for _, c := range comments {
		var was launchMarker
		if !e.decodeLast(c, "launch", &was) || was.ID != run.ID {
			continue
		}
		if was.Ended != nil {
			return nil
		}
		i := strings.LastIndex(c.Body, "<!-- orthanc:")
		_, below, _ := strings.Cut(c.Body[i:], "-->")
		return e.GitHub.UpdateComment(ctx, run.Repo, c.ID, c.Body[:i]+marker.MustEncode("launch", m)+below)
	}
	_, err = e.GitHub.CreateComment(ctx, run.Repo, run.Issue, fmt.Sprintf(
		"The %s run `%s` ended. The comment from its start is missing, so this one keeps its numbers for the card's total.\n\n%s",
		strings.ToLower(string(run.Lane)), run.ID, marker.MustEncode("launch", m)))
	return err
}

func (e *Engine) endOf(run *runner.State, cancelled bool) *runEnd {
	end := &runEnd{Outcome: endLabel(run, cancelled), Seconds: int64(e.lengthOf(run, cancelled).Round(time.Second).Seconds()), Limit: int64(run.Deadline.Seconds())}
	if o := run.Outcome; o != nil {
		end.Pushed, end.Saved, end.Usage = o.Pushed, o.Saved, o.Usage
	} else if run.RetryAt != nil && !cancelled {
		end.Outcome = outcomeUsageLimit // the outcome went with the pod during the hold
	}
	if end.Outcome == outcomeFailed {
		end.Why = whyFailed(run)
	}
	return end
}

// runWords is how orthanc's comments about a run name its lane.
var runWords = regexp.MustCompile(`^(?:\*\*)?(?:The|Stopped the|Proposed description\*\* from the) (refining|planning|building) run\b`)

// laneIn takes a run's lane from the words of orthanc's comment about it. It is
// empty if they don't name one.
func laneIn(body string) lane.Lane {
	if m := runWords.FindStringSubmatch(body); m != nil {
		for _, l := range []lane.Lane{lane.Refining, lane.Planning, lane.Building} {
			if strings.EqualFold(m[1], string(l)) {
				return l
			}
		}
	}
	return ""
}

// runRecords returns the runs that started on the issue, oldest first, and the
// IDs of those that orthanc retried. A run whose record is missing is found by
// the result it posted, on the issue or, in onPRs, on the card's pull requests.
// There are none unless at least one was recorded in full: a card that finished
// before that was done can't be added up.
func (e *Engine) runRecords(comments, onPRs []gh.Comment) (runs []launchMarker, retried map[string]bool) {
	retried = map[string]bool{}
	full := false
	add := func(m launchMarker, c gh.Comment) {
		m.at = c.CreatedAt
		// A run can have several comments. One can also be there twice, if GitHub
		// took it but didn't confirm.
		i := slices.IndexFunc(runs, func(o launchMarker) bool { return o.ID == m.ID })
		if i < 0 {
			runs = append(runs, m)
			return
		}
		was := runs[i]
		if !m.recorded || was.Ended != nil && m.Ended == nil {
			return
		}
		// Its start comment tells when it ran. A revised plan is in the first plan's
		// comment, which is older than the run.
		if was.recorded {
			m.at = was.at
		}
		runs[i] = m
	}
	for _, c := range comments {
		var (
			started launchMarker
			again   retryMarker
			ended   runMarker
			planned planMarker
		)
		switch {
		case e.decodeLast(c, "launch", &started):
			full = full || started.Lane != ""
			// The marker is from before it held the lane if it has none.
			started.Lane = cmp.Or(started.Lane, laneIn(c.Body))
			started.recorded = true
			add(started, c)
		case e.decodeLast(c, "retry", &again):
			retried[again.Run] = true
			add(launchMarker{ID: again.Run, Lane: again.Lane}, c)
		case e.decodeLast(c, "run", &ended):
			if l := laneIn(c.Body); l != "" {
				add(launchMarker{ID: ended.ID, Lane: l}, c)
			}
		case e.decodeLast(c, "plan", &planned):
			add(launchMarker{ID: planned.Run, Lane: lane.Planning}, c)
		}
	}
	if !full {
		return nil, nil
	}
	for _, c := range onPRs {
		var ended runMarker
		if e.decodeLast(c, "run", &ended) {
			add(launchMarker{ID: ended.ID, Lane: lane.Building}, c)
		}
	}
	slices.SortStableFunc(runs, func(a, b launchMarker) int { return a.at.Compare(b.at) })
	return runs, retried
}

// onPRs returns what was said on prs: each one's description, then its comments.
func (e *Engine) onPRs(ctx context.Context, repo string, prs []gh.PR) ([]gh.Comment, error) {
	var all []gh.Comment
	for _, pr := range prs {
		comments, err := e.GitHub.Comments(ctx, repo, pr.Number)
		if err != nil {
			return nil, err
		}
		all = append(all, gh.Comment{Author: pr.Author, Body: pr.Body, CreatedAt: pr.CreatedAt})
		all = append(all, comments...)
	}
	return all, nil
}

// cardTotal adds up a card's runs, given oldest first. A card's runs never
// overlap, so that is the order they ran in.
func cardTotal(result string, runs []launchMarker, retried map[string]bool) metrics.Card {
	type earlier struct{ id, phase, outcome string }
	last := map[lane.Lane]earlier{}
	byPhase := map[string]*metrics.CardPhase{}
	pushed := false
	model, planned := metrics.None, metrics.None
	raised := map[tier.Tier]bool{}
	for _, r := range runs {
		var phase string
		switch before, again := last[r.Lane]; {
		case again && retried[before.id]:
			phase = metrics.Retry
		case again && before.outcome == outcomeUsageLimit:
			phase = before.phase // it does the held run's work
		case r.Lane == lane.Building && pushed:
			phase = metrics.Rebuild
		default:
			phase = strings.ToLower(string(r.Lane))
		}
		one := metrics.CardPhase{Name: phase, Runs: 1, NoTime: 1, NoUsage: 1}
		outcome := ""
		if end := r.Ended; end != nil {
			outcome = end.Outcome
			one.NoTime, one.Time = 0, time.Duration(end.Seconds)*time.Second
			// Tokens with no cost means that Claude's report was cut short.
			if end.Usage != nil && end.Usage.CostUSD > 0 {
				one.NoUsage, one.Usage = 0, *end.Usage
			}
		}
		last[r.Lane] = earlier{r.ID, phase, outcome}
		if r.Lane == lane.Building {
			pushed = pushed || r.Ended != nil && r.Ended.Pushed
			model, planned = oneOf(model, r.Model), oneOf(planned, string(r.PlanTier))
			if r.Tier != r.PlanTier {
				raised[r.Tier] = true
			}
		}
		if byPhase[phase] == nil {
			byPhase[phase] = &metrics.CardPhase{Name: phase}
		}
		byPhase[phase].Add(one)
	}
	card := metrics.Card{Result: result, Model: model, Tier: planned}
	if i := slices.IndexFunc(tier.All, func(t tier.Tier) bool { return raised[t] }); i >= 0 {
		card.Raised = tier.All[i]
	}
	for _, name := range metrics.Phases {
		if p := byPhase[name]; p != nil {
			card.Phases = append(card.Phases, *p)
		}
	}
	return card
}

// oneOf adds what a build had, or "" if that isn't known, to what the card's
// earlier builds had.
func oneOf(earlier, build string) string {
	switch {
	case build == "" || earlier == metrics.Unknown:
		return metrics.Unknown
	case earlier == metrics.None || earlier == build:
		return build
	}
	return metrics.Mixed
}

// maxCardChecks is how many closed cards one poll reads. It spreads out the
// reads after a restart, when every closed card is read once more.
const maxCardChecks = 5

// reportCards reports what each closed card on the board cost. The marker on the
// report keeps it to one. What it remembers is the cards that need nothing more,
// those whose report GitHub refused, and those it has looked at.
func (e *Engine) reportCards(ctx context.Context, views []controller.View, busy map[string]runner.State) {
	if e.cardsSeen == nil {
		e.cardsSeen = map[string]bool{}
	}
	var cards []gh.Card
	for _, v := range views {
		c := v.Card
		k := key(c.Issue.Repo, c.Issue.Number)
		if c.Issue.State != "CLOSED" {
			delete(e.cardsSeen, k)
			continue
		}
		if _, running := busy[k]; !running && !e.cardsSeen[k] && c.Issue.CommentCount > 0 {
			cards = append(cards, c)
		}
	}
	// A card is in the map once it was looked at, and true once it is settled. The
	// cards that wait for their pull request must not keep the others out.
	seen := func(c gh.Card) int {
		if _, ok := e.cardsSeen[key(c.Issue.Repo, c.Issue.Number)]; ok {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(cards, func(a, b gh.Card) int {
		return cmp.Or(cmp.Compare(seen(a), seen(b)), movedAt(b).Compare(movedAt(a)), cmp.Compare(b.Issue.Number, a.Issue.Number))
	})
	for _, c := range cards[:min(len(cards), maxCardChecks)] {
		settled, err := e.reportCard(ctx, c)
		switch {
		case gh.IsRefused(err):
			// Trying it on every poll could keep other cards from their reports.
			settled = true
			e.Log.ErrorContext(ctx, "GitHub refused to let orthanc report what the card cost; it tries again only once the issue is reopened and closed, or after a restart", "issue", c.Issue.Number, "err", err)
		case err != nil:
			e.Log.ErrorContext(ctx, "report what the card cost; will retry", "issue", c.Issue.Number, "err", err)
		}
		e.cardsSeen[key(c.Issue.Repo, c.Issue.Number)] = settled
	}
}

// cardTotalMarker records on the issue what was last reported for its card.
type cardTotalMarker struct {
	Result string `json:"result"`
	Runs   int    `json:"runs"`
}

// reportCard reports what a closed card cost, unless that is on the issue
// already, and reports whether nothing more is owed.
func (e *Engine) reportCard(ctx context.Context, c gh.Card) (settled bool, err error) {
	repo, n := c.Issue.Repo, c.Issue.Number
	comments, err := e.GitHub.Comments(ctx, repo, n)
	if err != nil {
		return false, err
	}
	runs, _ := e.runRecords(comments, nil)
	if len(runs) == 0 {
		return true, nil
	}
	var branches []string
	for _, r := range runs {
		branches = append(branches, r.Branch)
	}
	prs, err := e.cardPRs(ctx, c, branches)
	if err != nil {
		return false, err
	}
	merged, open := mergedOf(prs)
	result := metrics.Merged
	if len(merged) == 0 {
		if open {
			return false, nil // it can still merge
		}
		result = metrics.Closed
	}
	onPRs, err := e.onPRs(ctx, repo, prs)
	if err != nil {
		return false, err
	}
	runs, retried := e.runRecords(comments, onPRs)
	card := cardTotal(result, runs, retried)
	total := card.Total()
	now := cardTotalMarker{Result: result, Runs: total.Runs}
	var was cardTotalMarker
	i := slices.IndexFunc(comments, func(c gh.Comment) bool { return e.decodeLast(c, "card-total", &was) })
	if i >= 0 && was == now {
		return true, nil
	}
	body := cardReport(card) + "\n\n" + marker.MustEncode("card-total", now)
	if i >= 0 {
		err = e.GitHub.UpdateComment(ctx, repo, comments[i].ID, body)
	} else {
		_, err = e.GitHub.CreateComment(ctx, repo, n, body)
	}
	if err != nil {
		return false, err
	}
	e.Log.InfoContext(ctx, "card finished", "repo", repo, "issue", n, "result", result, "model", card.Model, "tier", card.Tier,
		"runs", total.Runs, "unknown_runs", total.NoUsage, "seconds", int64(total.Time.Seconds()),
		"cost_usd", math.Round(total.Usage.CostUSD*1e4)/1e4, "tokens", tokensOf(total))
	// A card that was closed, reopened and closed again is counted once for each
	// result.
	if e.Metrics != nil && was.Result != result {
		e.Metrics.CardFinished(card)
	}
	return true, nil
}

// expectCards has the metrics ready for cards at each tier, on the model that it
// builds with now. A retry, or a change of settings, can add a second model.
func (e *Engine) expectCards(ctx context.Context, views []controller.View) {
	if e.Metrics == nil || len(views) == 0 {
		return
	}
	done := map[[2]string]bool{}
	expect := func(model, t string) {
		if k := [2]string{model, t}; !done[k] {
			done[k] = true
			e.Metrics.ExpectCards(model, t)
		}
	}
	expect(metrics.Mixed, metrics.Mixed)
	for _, v := range views {
		seen := map[string]bool{}
		for _, t := range tier.All {
			model, _ := e.modelFor(ctx, v.Card.Issue.Repo, lane.Building, t)
			expect(model, string(t))
			expect(metrics.Mixed, string(t))
			if seen[model] { // a card can change between two tiers and keep its model
				expect(model, metrics.Mixed)
			}
			seen[model] = true
		}
	}
}

var phaseTitles = map[string]string{
	metrics.Refining: "Refining", metrics.Planning: "Planning", metrics.Building: "Building",
	metrics.Retry: "Retries", metrics.Rebuild: "Rebuilds",
}

// cardReport is the comment that says what a card cost.
func cardReport(card metrics.Card) string {
	t := card.Total()
	how := "merged"
	if card.Result == metrics.Closed {
		how = "closed without a merged pull request"
	}
	length := "time unknown"
	if t.NoTime < t.Runs {
		length = shortDuration(t.Time)
	}
	usage := "cost and tokens unknown"
	if t.NoUsage < t.Runs {
		usage = shortCost(t.Usage.CostUSD) + ", " + shortCount(tokensOf(t)) + " tokens"
		if t.Usage.CostUSD >= 0.005 {
			usage = "about " + usage
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "This card was %s after %s: %s, %s.", how, countRuns(t.Runs), length, usage)
	switch {
	case t.NoUsage == 0:
	case t.NoTime == t.NoUsage:
		fmt.Fprintf(&b, " **The time and usage of %s are unknown and aren't included.**", countRuns(t.NoUsage))
	case t.NoTime == 0:
		fmt.Fprintf(&b, " **The usage of %s is unknown and isn't included.**", countRuns(t.NoUsage))
	default:
		fmt.Fprintf(&b, " **The usage of %s is unknown and isn't included, nor is the time of %d of them.**", countRuns(t.NoUsage), t.NoTime)
	}
	b.WriteString(tierReport(card) + "\n\n| | Runs | Time | Cost | Tokens |\n|---|---|---|---|---|\n")
	for _, p := range card.Phases {
		cell := func(known string, missing int) string {
			switch missing {
			case 0:
				return known
			case p.Runs:
				return "unknown"
			}
			return fmt.Sprintf("%s + %d unknown", known, missing)
		}
		fmt.Fprintf(&b, "| %s | %d | %s | %s | %s |\n", phaseTitles[p.Name], p.Runs,
			cell(shortDuration(p.Time), p.NoTime), cell(shortCost(p.Usage.CostUSD), p.NoUsage), cell(shortCount(tokensOf(p)), p.NoUsage))
	}
	b.WriteString("\nCosts are Claude Code's estimates at API prices, not money spent on a subscription. Tokens include cache reads and writes.")
	return b.String()
}

// tierReport says which build tier a card's plan chose. It is empty if the card
// was never built.
func tierReport(card metrics.Card) string {
	if card.Tier == metrics.None {
		return ""
	}
	s := "\n\nBuild tier: " + card.Tier
	switch card.Tier {
	case metrics.Mixed:
		s += ", because it changed between builds"
	case metrics.Unknown:
		s += ", because a build didn't record it"
	}
	s += "."
	if card.Raised != "" {
		s += fmt.Sprintf(" A retry raised a build to %s.", card.Raised)
	}
	return s
}

func tokensOf(p metrics.CardPhase) int64 {
	u := p.Usage
	return u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheCreationTokens
}

func countRuns(n int) string {
	if n == 1 {
		return "1 run"
	}
	return fmt.Sprintf("%d runs", n)
}

func shortDuration(d time.Duration) string {
	if d >= time.Minute {
		d = d.Round(time.Minute)
	}
	return formatDuration(d)
}

func shortCost(usd float64) string {
	if usd < 0.005 {
		return "under $0.01"
	}
	return fmt.Sprintf("$%.2f", usd)
}

func shortCount(n int64) string {
	switch {
	case n >= 100_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.0fk", float64(n)/1e3)
	}
	return strconv.FormatInt(n, 10)
}
