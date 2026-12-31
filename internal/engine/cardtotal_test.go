package engine_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/controller"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/runner"
	"github.com/petebeegle-lab/orthanc/internal/tier"
)

const cardBranch = "orthanc/7-add-the-thing"

// reports are orthanc's comments on issue 7 that say what the card cost.
func (w *world) reports() []string {
	var out []string
	for _, c := range w.gh.comments[7] {
		if ok, _ := marker.Decode(c.Body, "card-total", new(any)); ok {
			out = append(out, c.Body)
		}
	}
	return out
}

// report is the one report on issue 7, without its marker.
func (w *world) report() string {
	w.t.Helper()
	rs := w.reports()
	if len(rs) != 1 {
		w.t.Fatalf("%d reports, want 1; comments:\n%s\nlog:\n%s", len(rs), w.gh.bodies(7), w.log)
	}
	text, _, _ := strings.Cut(rs[0], "\n\n<!--")
	return text
}

// closes closes the issue, with a pull request from branch in the given state.
func (w *cardWorld) closes(branch string, pr gh.PR) {
	w.gh.lists = map[string][]gh.PR{branch: {pr}}
	w.card.Issue.State = "CLOSED"
}

func (w *cardWorld) merges() { w.closes(cardBranch, gh.PR{Number: 41, State: "closed", Merged: true}) }

// past puts the record of an earlier run on issue 7. A nil end is a run whose end
// was never recorded.
func (w *cardWorld) past(id string, l lane.Lane, model string, end map[string]any) {
	m := map[string]any{"id": id, "lane": l, "model": model, "branch": cardBranch}
	if end != nil {
		m["ended"] = end
	}
	w.gh.commentAt(7, self, "started\n\n"+marker.MustEncode("launch", m), t0)
}

func (w *cardWorld) retryOf(id string, l lane.Lane) {
	w.gh.commentAt(7, self, "retrying\n\n"+marker.MustEncode("run", map[string]string{"id": id})+"\n\n"+marker.MustEncode("retry", map[string]any{"run": id, "lane": l}), t0)
}

func ended(outcome string, minutes int, pushed bool, usd float64) map[string]any {
	end := map[string]any{"outcome": outcome, "seconds": 60 * minutes, "pushed": pushed}
	if usd > 0 {
		end["usage"] = map[string]any{"input": 1000, "costUSD": usd}
	}
	return end
}

const wholeReport = `This card was merged after 4 runs: 31m, about $1.12, 2.1M tokens. **The usage of 1 run is unknown and isn't included.**

Build tier: normal. A retry raised a build to hard.

| | Runs | Time | Cost | Tokens |
|---|---|---|---|---|
| Planning | 1 | 4m | $0.21 | 0.4M |
| Building | 1 | 3m | unknown | unknown |
| Retries | 1 | 12m | $0.55 | 1.1M |
| Rebuilds | 1 | 12m | $0.36 | 0.6M |

Costs are Claude Code's estimates at API prices, not money spent on a subscription. Tokens include cache reads and writes.`

// life counts what happened to a card so far.
type life struct {
	plans, builds int // that ended
	stuck         int // cancelled because their Job never started
}

// live takes the card from Ready to a merge, and returns how many runs it had to
// cancel because their Job never started.
func (w *cardWorld) live() (stuck int) {
	w.t.Helper()
	w.at(lane.Ready, "petebeegle")
	var l life
	w.goOn(&l)
	if w.card.Lane != string(lane.Done) || l.plans != 1 || l.builds != 3 {
		w.t.Fatalf("the card is in %q after %d plans and %d builds; log:\n%s", w.card.Lane, l.plans, l.builds, w.log)
	}
	return l.stuck
}

// goOn takes the card as far as it gets in 40 polls, the way people and Kubernetes
// would: it is planned, built, fails, is retried, reviewed, rebuilt and merged. It
// reacts to what it finds, so that a failed write only makes it take longer. A card
// that waits can go on later with the same l.
func (w *cardWorld) goOn(l *life) {
	w.t.Helper()
	for range 40 {
		w.poll()
		busy := false
		for id, st := range w.runs.states {
			switch {
			case st.Done():
				busy = true
			case st.Phase == runner.Pending:
				// A person drags a stuck card out of the lane and back.
				busy = true
				l.stuck++
				back := st.Lane
				w.at(lane.Backlog, "petebeegle")
				w.poll()
				w.at(back, "petebeegle")
			case st.Lane == lane.Planning:
				busy = true
				l.plans++
				w.ends(id, 4, outcome(agentrun.Plan, "1. Do it.", false), spent(0.21, 400_000))
			default:
				busy = true
				l.builds++
				switch l.builds {
				case 1:
					w.ends(id, 3, nil, nil)
				case 2:
					w.ends(id, 12, outcome(agentrun.Summary, "done", true), spent(0.55, 1_100_000))
				default:
					o := outcome(agentrun.Summary, "changed", true)
					o.Result.RemainingChecks = []string{"Look."} // changes the description
					w.ends(id, 12, o, spent(0.36, 600_000))
				}
			}
			break
		}
		switch {
		case busy:
		case w.card.Lane == string(lane.PlanReview), w.card.Lane == string(lane.PRReview) && l.builds == 2:
			w.at(lane.Building, "petebeegle")
		case w.card.Lane == string(lane.PRReview) && w.card.Issue.State == "OPEN":
			w.merges()
		}
	}
}

func TestAMergedCardReportsWhatAllItsRunsCost(t *testing.T) {
	for name, fresh := range map[string]bool{"one controller": false, "a restart before every poll": true} {
		t.Run(name, func(t *testing.T) {
			w := newCardWorld(t)
			w.fresh = fresh
			w.live()
			if got := w.report(); got != wholeReport {
				t.Errorf("report =\n%s\nwant\n%s", got, wholeReport)
			}
			if len(w.metrics.cards) != 1 {
				t.Fatalf("metrics counted %d cards, want 1", len(w.metrics.cards))
			}
			c := w.metrics.cards[0]
			if tot := c.Total(); c.Result != "merged" || c.Model != "claude-opus-5-6" || c.Tier != "normal" || tot.Runs != 4 || tot.NoUsage != 1 || tot.NoTime != 0 || tot.Time != 31*time.Minute {
				t.Errorf("metrics got %+v", c)
			}
			if n := strings.Count(w.log.String(), `msg="card finished"`); n != 1 {
				t.Errorf("logged %d times, want once", n)
			}
			for _, want := range []string{"issue=7", "result=merged", "model=claude-opus-5-6", "tier=normal", "runs=4", "unknown_runs=1", "seconds=1860", "cost_usd=1.12", "tokens=2100000"} {
				if !strings.Contains(w.log.String(), want) {
					t.Errorf("the log lacks %q", want)
				}
			}
		})
	}
}

func TestAFailureAtAnyWriteNeverGivesAWrongTotalOrASecondReport(t *testing.T) {
	clean := newCardWorld(t)
	f := &faults{}
	clean.gh.faults, clean.runs.faults = f, f
	clean.live()
	if f.writes < 20 {
		t.Fatalf("only %d writes", f.writes)
	}
	for at := 1; at <= f.writes; at++ {
		for _, after := range []bool{false, true} {
			t.Run(fmt.Sprintf("write %d, after %v", at, after), func(t *testing.T) {
				w := newCardWorld(t)
				w.fresh = true
				f := &faults{at: at, after: after}
				w.gh.faults, w.runs.faults = f, f
				stuck := w.live()
				got := w.report()
				switch {
				case stuck == 0 && got != wholeReport:
					t.Errorf("report =\n%s\nwant\n%s", got, wholeReport)
				case stuck > 0 && (!strings.Contains(got, fmt.Sprintf("after %d runs", 4+stuck)) || !strings.Contains(got, "about $1.12, 2.1M tokens. **The usage of 2 runs is unknown")):
					t.Errorf("with %d cancelled runs, report =\n%s", stuck, got)
				}
				if n := len(w.metrics.cards); n > 1 {
					t.Errorf("metrics counted the card %d times", n)
				}
			})
		}
	}
}

func TestTheTotalSortsRunsIntoPhases(t *testing.T) {
	const m = "opus"
	b, p := lane.Building, lane.Planning
	cases := map[string]struct {
		runs  func(w *cardWorld)
		model string
		want  string // each phase with its runs, how many lack a time and usage
	}{
		"planned twice, no build": {func(w *cardWorld) {
			w.past("a", p, m, ended("plan", 1, false, 1))
			w.past("b", p, m, ended("plan", 1, false, 1))
		}, "none", "planning 2/0/0"},
		"refined": {func(w *cardWorld) { w.past("a", lane.Refining, m, ended("refinement", 1, false, 1)) }, "none", "refining 1/0/0"},
		"a build after a question isn't a rebuild": {func(w *cardWorld) {
			w.past("a", b, m, ended("question", 1, false, 1))
			w.past("b", b, m, ended("summary", 1, true, 1))
		}, m, "building 2/0/0"},
		"a build after one that timed out and pushed": {func(w *cardWorld) {
			w.past("a", b, m, ended("timed_out", 1, true, 1))
			w.past("b", b, m, ended("summary", 1, true, 1))
		}, m, "building 1/0/0, rebuild 1/0/0"},
		"a relaunch after a hold": {func(w *cardWorld) {
			w.past("a", b, m, ended("summary", 1, true, 1))
			w.past("b", b, m, ended("failed", 1, false, 1))
			w.retryOf("b", b)
			w.past("c", b, m, ended("usage_limit", 1, false, 1))
			w.past("d", b, m, ended("summary", 1, true, 1))
			w.past("e", b, m, ended("summary", 1, true, 1))
		}, m, "building 1/0/0, retry 2/0/0, rebuild 2/0/0"},
		"a retry in another lane": {func(w *cardWorld) {
			w.past("a", p, m, ended("failed", 1, false, 1))
			w.retryOf("a", p)
			w.past("b", p, m, ended("plan", 1, false, 1))
			w.past("c", b, m, ended("summary", 1, true, 1))
		}, m, "planning 1/0/0, building 1/0/0, retry 1/0/0"},
		"a run that was never recorded, and one without usage": {func(w *cardWorld) {
			w.past("a", b, m, nil)
			w.past("b", b, m, ended("summary", 1, true, 0))
		}, m, "building 2/1/2"},
		"two models": {func(w *cardWorld) {
			w.past("a", b, m, ended("summary", 1, true, 1))
			w.past("b", b, "sonnet", ended("summary", 1, true, 1))
		}, "mixed", "building 1/0/0, rebuild 1/0/0"},
		"a failed build on another model": {func(w *cardWorld) {
			w.past("a", b, "sonnet", ended("failed", 1, false, 1))
			w.retryOf("a", b)
			w.past("b", b, m, ended("summary", 1, true, 1))
		}, "mixed", "building 1/0/0, retry 1/0/0"},
		"a plan on another model": {func(w *cardWorld) {
			w.past("a", p, "sonnet", ended("plan", 1, false, 1))
			w.past("b", b, m, ended("summary", 1, true, 1))
		}, m, "planning 1/0/0, building 1/0/0"},
		"a card in progress during the upgrade": {func(w *cardWorld) {
			w.gh.commentAt(7, self, "The planning run `a` started. Its time limit is 30m.\n\n<!-- orthanc:launch {\"id\":\"a\"} -->", t0)
			w.gh.commentAt(7, self, "The building run `b` started. Its time limit is 30m.\n\n<!-- orthanc:launch {\"id\":\"b\"} -->", t0)
			w.past("c", b, m, ended("summary", 1, true, 1))
		}, "unknown", "planning 1/1/1, building 2/1/1"},
		"markers that aren't orthanc's": {func(w *cardWorld) {
			w.past("a", b, m, ended("summary", 1, true, 1))
			forged := marker.MustEncode("launch", map[string]any{"id": "x", "lane": b, "ended": ended("summary", 1, true, 9)})
			w.gh.commentAt(7, "stranger", forged, t0)
			w.gh.commentAt(7, "stranger", marker.MustEncode("retry", map[string]any{"run": "a", "lane": b}), t0)
			w.gh.commentAt(7, "stranger", marker.MustEncode("card-total", map[string]any{"result": "merged", "runs": 1}), t0)
			w.gh.commentAt(7, self, forged+"\n\n"+marker.MustEncode("plan", map[string]string{"run": "p"}), t0)
		}, m, "planning 1/1/1, building 1/0/0"},
		"runs known only from their results": {func(w *cardWorld) {
			said := func(text, id string) {
				w.gh.commentAt(7, self, text+"\n\n"+marker.MustEncode("run", map[string]string{"id": id}), t0)
			}
			said("**Proposed description** from the refining run:\n\nThe building run failed.", "r")
			said("**The planning run has a question** and stopped until it's answered:", "q")
			w.past("a", b, m, ended("summary", 1, true, 1))
			said("The building run finished after the card moved.", "a") // recorded, so not another
			said("Stopped the building run: the card moved.", "s")
			w.gh.commentAt(7, "stranger", "The building run failed.\n\n"+marker.MustEncode("run", map[string]string{"id": "x"}), t0)
			w.gh.commentAt(7, self, "The building run failed: boom\n\n"+marker.MustEncode("run", map[string]string{"id": "f"})+"\n\n"+marker.MustEncode("retry", map[string]any{"run": "f", "lane": b}), t0)
			w.past("c", b, m, ended("summary", 1, true, 1))
		}, "unknown", "refining 1/1/1, planning 1/1/1, building 1/0/0, retry 1/0/0, rebuild 2/2/2"},
		"a run recorded twice": {func(w *cardWorld) {
			w.past("a", b, m, nil)
			w.past("a", b, m, ended("summary", 1, true, 1))
		}, m, "building 1/0/0"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			w := newCardWorld(t)
			tc.runs(w)
			w.at(lane.Done, "petebeegle")
			w.merges()
			w.poll()
			if len(w.metrics.cards) != 1 {
				t.Fatalf("metrics counted %d cards, want 1; log:\n%s", len(w.metrics.cards), w.log)
			}
			c := w.metrics.cards[0]
			var got []string
			for _, p := range c.Phases {
				got = append(got, fmt.Sprintf("%s %d/%d/%d", p.Name, p.Runs, p.NoTime, p.NoUsage))
			}
			if s := strings.Join(got, ", "); s != tc.want || c.Model != tc.model {
				t.Errorf("got %s on %s, want %s on %s", s, c.Model, tc.want, tc.model)
			}
		})
	}
}

func TestAReportNeverShowsUnknownAsZero(t *testing.T) {
	const b = lane.Building
	cases := map[string]struct {
		runs []map[string]any
		want []string
	}{
		"nothing is known":         {[]map[string]any{nil}, []string{"after 1 run: time unknown, cost and tokens unknown. **The time and usage of 1 run are unknown and aren't included.**", "| Building | 1 | unknown | unknown | unknown |"}},
		"no usage":                 {[]map[string]any{ended("failed", 3, false, 0)}, []string{"after 1 run: 3m, cost and tokens unknown. **The usage of 1 run", "| Building | 1 | 3m | unknown | unknown |"}},
		"part of a row":            {[]map[string]any{ended("question", 3, false, 0.5), nil}, []string{"after 2 runs: 3m, about $0.50, 1k tokens. **The time and usage of 1 run are", "| Building | 2 | 3m + 1 unknown | $0.50 + 1 unknown | 1k + 1 unknown |"}},
		"tokens without a cost":    {[]map[string]any{{"outcome": "failed", "seconds": 180, "usage": map[string]any{"input": 1000}}}, []string{"3m, cost and tokens unknown. **The usage of 1 run"}},
		"more usage than time":     {[]map[string]any{ended("failed", 3, false, 0), nil}, []string{"**The usage of 2 runs is unknown and isn't included, nor is the time of 1 of them.**"}},
		"a cost under half a cent": {[]map[string]any{ended("question", 0, false, 0.001)}, []string{"0s, under $0.01, 1k tokens.", "| under $0.01 |"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			w := newCardWorld(t)
			for i, end := range tc.runs {
				w.past(fmt.Sprint("r", i), b, "opus", end)
			}
			w.at(lane.Done, "petebeegle")
			w.merges()
			w.poll()
			got := w.report()
			wantAll(t, got, tc.want...)
			if strings.Contains(got, "$0.00") {
				t.Errorf("report shows $0.00:\n%s", got)
			}
		})
	}
}

func TestACardClosedWithoutAMergeIsCountedAsClosed(t *testing.T) {
	w := newCardWorld(t)
	id := w.start(lane.Building)
	w.ends(id, 12, outcome(agentrun.Summary, "done", true), spent(0.55, 400_000))
	w.poll()
	w.closes(cardBranch, gh.PR{Number: 41, State: "open"})
	w.poll()
	w.poll()
	if n := len(w.reports()); n != 0 {
		t.Fatalf("%d reports while the pull request is open, want none", n)
	}
	w.closes(cardBranch, gh.PR{Number: 41, State: "closed"})
	w.poll()
	if got := w.report(); !strings.HasPrefix(got, "This card was closed without a merged pull request after 1 run: 12m, about $0.55") {
		t.Errorf("report = %s", got)
	}

	// Reopened, built again and merged.
	w.card.Issue.State = "OPEN"
	id = w.start(lane.Building)
	w.ends(id, 10, outcome(agentrun.Summary, "more", true), spent(0.45, 400_000))
	w.poll()
	w.merges()
	w.poll()
	w.poll()
	if got := w.report(); !strings.HasPrefix(got, "This card was merged after 2 runs: 22m, about $1.00") {
		t.Errorf("report = %s", got)
	}
	var results []string
	for _, c := range w.metrics.cards {
		results = append(results, c.Result)
	}
	if !slices.Equal(results, []string{"closed", "merged"}) {
		t.Errorf("metrics counted %v, want it once as closed and once as merged", results)
	}
}

func TestACardMergedTwiceIsCountedOnce(t *testing.T) {
	w := newCardWorld(t)
	w.past("a", lane.Building, "opus", ended("summary", 1, true, 1))
	w.at(lane.Done, "petebeegle")
	w.merges()
	w.poll()
	w.card.Issue.State = "OPEN"
	w.poll()
	w.past("b", lane.Building, "opus", ended("summary", 1, true, 1))
	w.merges()
	w.poll()
	if got := w.report(); !strings.Contains(got, "after 2 runs") {
		t.Errorf("report = %s", got)
	}
	if len(w.metrics.cards) != 1 {
		t.Errorf("metrics counted the card %d times, want once", len(w.metrics.cards))
	}
}

func TestACardFinishedBeforeRunsWereRecordedGetsNoReport(t *testing.T) {
	w := newCardWorld(t)
	w.gh.commentAt(7, self, "The building run `a` started.\n\n"+marker.MustEncode("launch", map[string]string{"id": "a"}), t0)
	w.at(lane.Done, "petebeegle")
	w.merges()
	w.poll()
	if len(w.reports()) != 0 || len(w.metrics.cards) != 0 {
		t.Errorf("reported a card with no recorded run:\n%s", w.gh.bodies(7))
	}
}

func TestARenamedCardStillFindsItsMergedPullRequest(t *testing.T) {
	w := newCardWorld(t)
	w.past("a", lane.Building, "opus", ended("summary", 1, true, 1))
	w.card.Issue.Title = "Another name"
	w.at(lane.Done, "petebeegle")
	w.merges()
	w.poll()
	if got := w.report(); !strings.HasPrefix(got, "This card was merged") {
		t.Errorf("report = %s", got)
	}
}

func TestRunsKnownOnlyFromAPullRequestAreCountedInOrder(t *testing.T) {
	ran := func(id string) string { return "done\n\n" + marker.MustEncode("run", map[string]string{"id": id}) }
	for name, tc := range map[string]struct {
		author string
		merged bool
		want   string
	}{
		"merged":               {self, true, "building 2/1/1, rebuild 2/1/1"},
		"closed":               {self, false, "building 2/1/1, rebuild 2/1/1"},
		"a stranger's markers": {"stranger", true, "building 1/0/0, rebuild 1/0/0"},
		"a namesake's markers": {namesake, true, "building 1/0/0, rebuild 1/0/0"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newCardWorld(t)
			at := func(minutes int) time.Time { return t0.Add(time.Duration(minutes) * time.Minute) }
			record := func(id string, minutes int) {
				w.gh.commentAt(7, self, marker.MustEncode("launch", map[string]any{"id": id, "lane": lane.Building, "model": "opus", "branch": cardBranch, "ended": ended("summary", 1, true, 1)}), at(minutes))
			}
			record("b", 20)
			record("d", 40)
			w.gh.commentAt(41, tc.author, ran("b"), at(25))
			w.gh.commentAt(41, tc.author, ran("c"), at(35))
			w.at(lane.Done, "petebeegle")
			w.closes(cardBranch, gh.PR{Number: 41, State: "closed", Merged: tc.merged, Author: account(tc.author), Body: ran("a"), CreatedAt: at(10)})
			w.poll()
			if len(w.metrics.cards) != 1 {
				t.Fatalf("metrics counted %d cards, want 1; log:\n%s", len(w.metrics.cards), w.log)
			}
			var got []string
			for _, p := range w.metrics.cards[0].Phases {
				got = append(got, fmt.Sprintf("%s %d/%d/%d", p.Name, p.Runs, p.NoTime, p.NoUsage))
			}
			if s := strings.Join(got, ", "); s != tc.want {
				t.Errorf("got %s, want %s", s, tc.want)
			}
		})
	}
}

func TestACardThatCannotBeReadIsReportedLater(t *testing.T) {
	w := newCardWorld(t)
	w.past("a", lane.Building, "opus", ended("summary", 1, true, 1))
	w.at(lane.Done, "petebeegle")
	w.merges()
	w.gh.listErr = map[string]error{cardBranch: errFault}
	w.poll()
	if len(w.reports()) != 0 {
		t.Fatal("reported a card without knowing whether it merged")
	}
	w.gh.listErr = nil
	w.poll()
	w.report()
}

func TestSettledCardsAreNotReadAgainAndFiveAreReadPerPoll(t *testing.T) {
	w := newCardWorld(t)
	w.gh.lists = map[string][]gh.PR{}
	var views []controller.View
	for n := 1; n <= 7; n++ {
		w.gh.commentAt(n, self, marker.MustEncode("launch", map[string]any{"id": "a", "lane": lane.Building, "ended": ended("summary", 1, true, 1)}), t0)
		views = append(views, controller.View{Card: gh.Card{Lane: string(lane.Done), LastMove: &gh.Move{Actor: account("petebeegle"), At: t0.Add(time.Duration(n) * time.Minute)},
			Issue: gh.Issue{Repo: repo, Number: n, Title: "Add the thing", State: "CLOSED", CommentCount: 1}}})
	}
	// The five that moved last wait for their pull requests. They must not keep the
	// others out.
	for _, n := range []int{3, 4, 5, 6, 7} {
		w.gh.lists[branchOf(n)] = []gh.PR{{Number: 40 + n, State: "open"}}
	}
	poll := func() (reported []int, reads int) {
		before := w.gh.reads
		w.eng.Observe(t.Context(), config.Board{Owner: "petebeegle-lab", Project: 1, Repos: []string{"orthanc"}}, w.board, views)
		for n := 1; n <= 7; n++ {
			if len(w.gh.comments[n]) == 2 {
				reported = append(reported, n)
			}
		}
		return reported, w.gh.reads - before
	}
	if got, reads := poll(); len(got) != 0 || reads != 5 {
		t.Errorf("first poll reported %v with %d reads, want none with 5", got, reads)
	}
	if got, reads := poll(); !slices.Equal(got, []int{1, 2}) || reads != 5 {
		t.Errorf("after the second poll %v are reported with %d reads, want 1 and 2 with 5", got, reads)
	}
	if _, reads := poll(); reads != 5 {
		t.Errorf("a later poll made %d reads, want 5 for the cards that wait", reads)
	}
	w.gh.lists = nil
	poll()
	if got, reads := poll(); len(got) != 7 || reads != 0 {
		t.Errorf("%v reported, and %d reads once every card is settled", got, reads)
	}
}

func TestEachPollExpectsCardsAtEveryTierOnItsModel(t *testing.T) {
	w := newCardWorld(t)
	w.tiers = tier.Settings{tier.Hard: {Model: "opus"}, tier.Normal: {Model: "opus"}, tier.Small: {Model: "sonnet"}, tier.Mechanical: {Model: "haiku"}}
	w.restart()
	w.at(lane.Backlog, "petebeegle")
	w.poll()
	want := []string{"haiku mechanical", "mixed hard", "mixed mechanical", "mixed mixed", "mixed normal", "mixed small", "opus hard", "opus mixed", "opus normal", "sonnet small"}
	if got := slices.Sorted(slices.Values(w.metrics.expected)); !slices.Equal(got, want) {
		t.Errorf("expected cards on\n%q, want\n%q", got, want)
	}
}

func TestACardIsReportedOnceItsLastRunIsHandled(t *testing.T) {
	w := newCardWorld(t)
	id := w.start(lane.Building)
	w.merges()
	w.ends(id, 12, outcome(agentrun.Summary, "done", true), spent(0.55, 400_000))
	w.runs.cancelErr = errFault // so the Job is still there after the poll
	w.poll()
	if len(w.reports()) != 0 {
		t.Fatalf("reported while the run still had a Job:\n%s", w.report())
	}
	w.runs.cancelErr = nil
	w.poll()
	w.poll()
	if got := w.report(); !strings.Contains(got, "after 1 run: 12m, about $0.55") {
		t.Errorf("report = %s", got)
	}
}
