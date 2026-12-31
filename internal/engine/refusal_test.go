package engine_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/controller"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// refused is GitHub's lasting refusal of a REST call. For a GraphQL one, see
// forbidden.
var refused = &gh.HTTPError{Status: 403, Message: noPermission}

// The writes to GitHub that aren't moves, named for what they do.
const (
	startComment   = "start comment"
	runNumbers     = "run's numbers"
	planComment    = "plan"
	retryComment   = "retry comment"
	pullRequest    = "pull request"
	description    = "the pull request's description"
	summaryOnPR    = "summary on the pull request"
	summaryOnIssue = "summary on the issue"
	costReport     = "cost report"
)

func moveTo(l lane.Lane) string { return "move to " + string(l) }

// commentName names the write that leaves a comment with this body. A comment it
// doesn't know is named by its text, which no table of writes will list.
func commentName(body string) string {
	last := body[max(strings.LastIndex(body, "<!-- orthanc:"), 0):]
	kind, _, _ := strings.Cut(strings.TrimPrefix(last, "<!-- orthanc:"), " ")
	switch {
	case kind == "launch" && strings.Contains(body, "The comment from its start is missing"):
		return startComment // it stands in for one that was refused
	case kind == "launch" && strings.Contains(last, `"ended":`):
		return runNumbers
	case kind == "launch":
		return startComment
	case kind == "plan":
		return planComment
	case kind == "retry":
		return retryComment
	case kind == "card-total":
		return costReport
	case kind == "run" && strings.HasPrefix(body, "Pushed new commits:"):
		return summaryOnPR
	case kind == "run" && strings.HasPrefix(body, "The building run pushed new commits to #41."):
		return summaryOnIssue
	}
	return body
}

// said names the comments on issue or pull request n, in order.
func (w *world) said(n int) []string {
	var out []string
	for _, c := range w.gh.comments[n] {
		out = append(out, commentName(c.Body))
	}
	return out
}

// refuseWrites has GitHub refuse the writes with these names for good. It returns
// how often each write was tried, by name. Pull requests and their descriptions are
// left out: their fakes have no hook that sees them.
func (w *world) refuseWrites(names ...string) map[string]int {
	tried := map[string]int{}
	w.gh.refuse = func(body string) error {
		name := commentName(body)
		tried[name]++
		if slices.Contains(names, name) {
			return refused
		}
		return nil
	}
	w.gh.refuseCard = func(step, _, to string) error {
		name := step + " to " + to
		tried[name]++
		if slices.Contains(names, name) {
			return forbidden
		}
		return nil
	}
	if slices.Contains(names, pullRequest) {
		w.gh.prErr = refused
	}
	if slices.Contains(names, description) {
		w.gh.updateErr = refused
	}
	return tried
}

const unknownReport = `This card was merged after 4 runs: time unknown, cost and tokens unknown. **The time and usage of 4 runs are unknown and aren't included.**

Build tier: normal. A retry raised a build to hard.

| | Runs | Time | Cost | Tokens |
|---|---|---|---|---|
| Planning | 1 | unknown | unknown | unknown |
| Building | 2 | unknown | unknown | unknown |
| Retries | 1 | unknown | unknown | unknown |

Costs are Claude Code's estimates at API prices, not money spent on a subscription. Tokens include cache reads and writes.`

// Every write to GitHub in a card's life is refused on every poll, with a new Engine
// each time. A card may wait at the refused write, but then it keeps its run's Job
// and starts no other run. A write that nothing depends on holds nothing up.
func TestACardWithAWriteThatIsAlwaysRefused(t *testing.T) {
	const (
		num, plan, retry, cost = runNumbers, planComment, retryComment, costReport
		start                  = startComment
	)
	onPR := []string{summaryOnPR}
	type row struct {
		refuse []string
		// What there is while the refusal lasts.
		lane      lane.Lane
		runs      int // launched
		prs, jobs int
		issue, pr []string // the comments
		// The report once the refusal is lifted, if it isn't wholeReport.
		report string
	}
	rows := []row{
		{refuse: []string{moveTo(lane.Planning)}, lane: lane.Ready},
		// Nothing recorded a run in full, so the card can't be added up.
		{refuse: []string{start}, lane: lane.Done, runs: 4, prs: 1, issue: []string{plan, retry}, pr: onPR, report: "none"},
		{refuse: []string{num}, lane: lane.Done, runs: 4, prs: 1, issue: []string{start, plan, start, retry, start, start, cost}, pr: onPR, report: unknownReport},
		{refuse: []string{plan}, lane: lane.Planning, runs: 1, jobs: 1, issue: []string{num}},
		{refuse: []string{moveTo(lane.PlanReview)}, lane: lane.Planning, runs: 1, jobs: 1, issue: []string{num, plan}},
		// The comment is what limits retries to one, so there is none without it.
		{refuse: []string{retry}, lane: lane.Building, runs: 2, jobs: 1, issue: []string{num, plan, num}},
		{refuse: []string{pullRequest}, lane: lane.Building, runs: 3, jobs: 1, issue: []string{num, plan, num, retry, num}},
		// The next poll finds its own pull request open, with the summary in it.
		{refuse: []string{moveTo(lane.PRReview)}, lane: lane.Building, runs: 3, prs: 1, jobs: 1, issue: []string{num, plan, num, retry, num}},
		// The comment on the pull request then lists the checks.
		{refuse: []string{description}, lane: lane.Done, runs: 4, prs: 1, issue: []string{num, plan, num, retry, num, num, cost}, pr: onPR},
		{refuse: onPR, lane: lane.Done, runs: 4, prs: 1, issue: []string{num, plan, num, retry, num, num, summaryOnIssue, cost}},
		// With nowhere to put the summary, the Job is the only copy.
		{refuse: []string{summaryOnPR, summaryOnIssue}, lane: lane.Building, runs: 4, prs: 1, jobs: 1, issue: []string{num, plan, num, retry, num, num}},
		{refuse: []string{moveTo(lane.Done)}, lane: lane.PRReview, runs: 4, prs: 1, issue: []string{num, plan, num, retry, num, num, cost}, pr: onPR},
		{refuse: []string{cost}, lane: lane.Done, runs: 4, prs: 1, issue: []string{num, plan, num, retry, num, num}, pr: onPR},
	}

	t.Run("the table has every write", func(t *testing.T) {
		w := newCardWorld(t)
		w.gh.faults = &faults{} // counts every write
		tried := w.refuseWrites()
		w.live()
		tried[pullRequest], tried[description] = len(w.gh.created), w.gh.updates
		var named int
		for _, n := range tried {
			named += n
		}
		if named != w.gh.faults.writes {
			t.Errorf("%d writes have a name, of %d: name the new one", named, w.gh.faults.writes)
		}
		listed := map[string]bool{}
		for _, r := range rows {
			if len(r.refuse) == 1 {
				listed[r.refuse[0]] = true
			}
		}
		got, want := slices.Sorted(maps.Keys(listed)), slices.Sorted(maps.Keys(tried))
		if !slices.Equal(got, want) {
			t.Errorf("the table refuses\n%q\nbut a card's life writes\n%q\nSay what should happen when each is refused.", got, want)
		}
	})

	for _, r := range rows {
		t.Run(strings.Join(r.refuse, " and "), func(t *testing.T) {
			w := newCardWorld(t)
			w.fresh = true
			w.refuseWrites(r.refuse...)
			w.at(lane.Ready, "petebeegle")
			var l life
			w.goOn(&l)

			if w.card.Lane != string(r.lane) {
				t.Errorf("the card is in %q, want %q", w.card.Lane, r.lane)
			}
			if a, b, c := len(w.runs.launched), len(w.gh.created), len(w.runs.states); a != r.runs || b != r.prs || c != r.jobs {
				t.Errorf("%d runs, %d pull requests and %d Jobs left; want %d, %d and %d", a, b, c, r.runs, r.prs, r.jobs)
			}
			if got := w.said(7); !slices.Equal(got, r.issue) {
				t.Errorf("comments on the issue:\n%q\nwant\n%q", got, r.issue)
			}
			if got := w.said(41); !slices.Equal(got, r.pr) {
				t.Errorf("comments on the pull request:\n%q\nwant\n%q", got, r.pr)
			}
			if t.Failed() {
				t.Fatalf("log:\n%s", w.log)
			}

			w.gh.refuse, w.gh.refuseCard, w.gh.prErr, w.gh.updateErr = nil, nil, nil, nil
			w.goOn(&l)
			if w.card.Lane != string(lane.Done) || len(w.runs.launched) != 4 || len(w.gh.created) != 1 || len(w.runs.states) != 0 {
				t.Errorf("once allowed: lane %q, %d runs, %d pull requests, %d Jobs left; want Done, 4, 1 and 0; log:\n%s",
					w.card.Lane, len(w.runs.launched), len(w.gh.created), len(w.runs.states), w.log)
			}
			switch r.report {
			case "none":
				if n := len(w.reports()); n != 0 {
					t.Errorf("%d reports, want none", n)
				}
			case "":
				r.report = wholeReport
				fallthrough
			default:
				if got := w.report(); got != r.report {
					t.Errorf("report =\n%s\nwant\n%s", got, r.report)
				}
			}
		})
	}
}

// A comment by orthanc is trusted, so the agent's summary must not bring a marker to
// the issue.
func TestASummaryThatMovesToTheIssueCannotForgeAMarker(t *testing.T) {
	forged := marker.MustEncode("retry", map[string]any{"run": "x", "lane": lane.Building})
	for _, pushed := range []bool{true, false} {
		t.Run(fmt.Sprintf("pushed %v", pushed), func(t *testing.T) {
			w := building(t)
			w.gh.prs[branch7] = &gh.PR{Number: 41, State: "open"}
			w.gh.refuses = map[int]error{41: refused}
			w.runs.finish("run1", outcome("summary", "Changed it. "+forged, pushed))
			w.poll()
			got := w.gh.others(7)
			if len(got) != 1 || w.card.Lane != string(lane.PRReview) {
				t.Fatalf("lane %q, want PR Review; the issue got:\n%s", w.card.Lane, w.gh.bodies(7))
			}
			says := "The building run made no new commits, so #41 is unchanged."
			if pushed {
				says = "The building run pushed new commits to #41."
			}
			wantAll(t, got[0].Body, says, "Changed it. &lt;!-- orthanc:retry")
			wantNone(t, got[0].Body, forged)
		})
	}
}

func TestARefusedRetryDoesNotHoldUpRetros(t *testing.T) {
	limited := &gh.HTTPError{Status: 403, RateLimited: true}
	failedRun := func(w *retroWorld) {
		w.put(8, lane.Building, 60)
		w.runs.states["b"] = &runner.State{ID: "b", Repo: repo, Issue: 8, Lane: lane.Building, Phase: runner.Failed}
	}
	refuseRetry := func(w *retroWorld, err error) {
		w.gh.refuse = func(body string) error {
			if commentName(body) == retryComment {
				return err
			}
			return nil
		}
	}
	refuseMove := func(w *retroWorld, err error) {
		w.gh.refuseCard = func(string, string, string) error { return err }
	}
	for name, tc := range map[string]struct {
		set    func(w *retroWorld)
		retros []int
	}{
		"the retry comment":               {func(w *retroWorld) { failedRun(w); refuseRetry(w, refused) }, []int{7}},
		"the move from Ready to Planning": {func(w *retroWorld) { w.put(8, lane.Ready, 60); refuseMove(w, forbidden) }, []int{7}},
		// These can pass, so the card is still owed its run first.
		"a rate limit on the comment": {func(w *retroWorld) { failedRun(w); refuseRetry(w, limited) }, nil},
		"a rate limit on the move": {func(w *retroWorld) {
			w.put(8, lane.Ready, 60)
			refuseMove(w, &gh.GraphQLError{Op: "Mutation", Message: "API rate limit exceeded"})
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			w := newRetroWorld(t)
			tc.set(w)
			w.poll()
			w.poll()
			w.wantRetros(tc.retros...)
			if got := launchedIssues(w.world); len(got) != len(tc.retros) {
				t.Fatalf("launched %v, want no run for card 8", got)
			}
			w.gh.refuse, w.gh.refuseCard = nil, nil
			w.poll()
			if got := launchedIssues(w.world); !slices.Contains(got, 8) {
				t.Errorf("launched %v, want card 8's run once GitHub allows it; log:\n%s", got, w.log)
			}
		})
	}
}

// closedWorld has cards 1 to n in Done, closed without a merge, each with one
// recorded run. The higher the number, the later the card moved.
func closedWorld(t *testing.T, n int) (w *cardWorld, views []controller.View, poll func()) {
	w = newCardWorld(t)
	w.gh.lists = map[string][]gh.PR{}
	for i := 1; i <= n; i++ {
		w.gh.commentAt(i, self, marker.MustEncode("launch", map[string]any{"id": "a", "lane": lane.Building, "ended": ended("summary", 1, true, 1)}), t0)
		views = append(views, controller.View{Card: gh.Card{Lane: string(lane.Done), LastMove: &gh.Move{Actor: account("petebeegle"), At: t0.Add(time.Duration(i) * time.Minute)},
			Issue: gh.Issue{Repo: repo, Number: i, Title: "Add the thing", State: "CLOSED", CommentCount: 1}}})
	}
	return w, views, func() {
		w.eng.Observe(t.Context(), config.Board{Owner: "petebeegle-lab", Project: 1, Repos: []string{"orthanc"}}, w.board, views)
	}
}

func TestRefusedReportsDoNotHoldUpOthers(t *testing.T) {
	w, views, poll := closedWorld(t, 6)
	tried := w.refuseWrites()
	w.gh.refuses = map[int]error{}
	for n := 2; n <= 6; n++ {
		w.gh.refuses[n] = refused
	}
	w.gh.lists[branchOf(1)] = []gh.PR{{Number: 41, State: "open"}}
	for range 3 {
		poll()
	}
	w.gh.lists[branchOf(1)] = []gh.PR{{Number: 41, State: "closed", Merged: true}}
	for range 3 {
		poll()
	}
	if got := w.said(1); !slices.Contains(got, costReport) {
		t.Errorf("card 1 has no report, only %q; log:\n%s", got, w.log)
	}
	if n := tried[costReport]; n != 6 {
		t.Errorf("tried %d reports, want one for each card", n)
	}
	if log := w.log.String(); strings.Contains(log, "will retry") || strings.Count(log, "GitHub refused to let orthanc report what the card cost") != 5 {
		t.Errorf("want each refusal logged once, with no promise to retry; log:\n%s", log)
	}

	// Closing the issue again is a way to ask for the report without a restart.
	w.gh.refuses = nil
	views[1].Card.Issue.State = "OPEN"
	poll()
	views[1].Card.Issue.State = "CLOSED"
	poll()
	if got := w.said(2); !slices.Contains(got, costReport) {
		t.Errorf("card 2 has no report after it was closed again, only %q", got)
	}
}

func TestAReportThatMayWorkLaterIsTriedAgain(t *testing.T) {
	for name, err := range map[string]error{
		"500":        &gh.HTTPError{Status: 500},
		"rate limit": &gh.HTTPError{Status: 403, RateLimited: true},
	} {
		t.Run(name, func(t *testing.T) {
			w, _, poll := closedWorld(t, 1)
			w.gh.refuses = map[int]error{1: err}
			poll()
			wantAll(t, w.log.String(), "will retry")
			w.gh.refuses = nil
			poll()
			if got := w.said(1); !slices.Contains(got, costReport) {
				t.Errorf("no report on the next poll, only %q", got)
			}
		})
	}
}
