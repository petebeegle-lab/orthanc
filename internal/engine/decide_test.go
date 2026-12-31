package engine_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/engine"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/runner"
	"github.com/petebeegle-lab/orthanc/internal/trust"
)

func running(l lane.Lane) *runner.State {
	return &runner.State{ID: "r1", Lane: l, Phase: runner.Running}
}

func finished(l lane.Lane, o *agentrun.Outcome) *runner.State {
	return &runner.State{ID: "r1", Lane: l, Phase: runner.Succeeded, Outcome: o}
}

func failed(l lane.Lane, reason string) *runner.State {
	return &runner.State{ID: "r1", Lane: l, Phase: runner.Failed, Reason: reason}
}

func timedOut(l lane.Lane) *runner.State {
	return &runner.State{ID: "r1", Lane: l, Phase: runner.Failed, Reason: "DeadlineExceeded", TimedOut: true}
}

func result(kind agentrun.Kind, pushed bool) *agentrun.Outcome {
	return &agentrun.Outcome{Result: &agentrun.Result{Kind: kind, Body: "body"}, Pushed: pushed}
}

func TestDecide(t *testing.T) {
	A := func(k engine.ActionKind, l lane.Lane) engine.Action { return engine.Action{Kind: k, Lane: l} }
	P := func(p engine.PostKind) engine.Action { return engine.Action{Kind: engine.Post, Post: p} }
	retire := engine.Action{Kind: engine.RetireRun}
	cancel := engine.Action{Kind: engine.CancelRun}
	hold := engine.Action{Kind: engine.Hold}
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name string
		in   engine.Input
		want []engine.Action
	}{
		// Starting work.
		{"human drags to Ready: plan it", engine.Input{Lane: lane.Ready, Mover: engine.Human},
			[]engine.Action{A(engine.Move, lane.Planning), A(engine.Launch, lane.Planning)}},
		{"stranger drags to Ready: ignore", engine.Input{Lane: lane.Ready, Mover: engine.Stranger}, nil},
		{"card in Ready with no recorded move: ignore", engine.Input{Lane: lane.Ready, Mover: engine.Nobody}, nil},
		{"human drags straight to Building: build", engine.Input{Lane: lane.Building, Mover: engine.Human},
			[]engine.Action{A(engine.Launch, lane.Building)}},
		{"human drags straight to Planning: plan", engine.Input{Lane: lane.Planning, Mover: engine.Human},
			[]engine.Action{A(engine.Launch, lane.Planning)}},
		{"orthanc moved to Planning but no run yet (crash): launch", engine.Input{Lane: lane.Planning, Mover: engine.Self},
			[]engine.Action{A(engine.Launch, lane.Planning)}},
		{"stranger drags to Building: ignore", engine.Input{Lane: lane.Building, Mover: engine.Stranger}, nil},
		{"human lanes need nothing", engine.Input{Lane: lane.PlanReview, Mover: engine.Human}, nil},
		{"Backlog needs nothing", engine.Input{Lane: lane.Backlog, Mover: engine.Human}, nil},

		// A split in Building: tickets to create, and nothing to build.
		{"human approves a split: create it, to Backlog", engine.Input{Lane: lane.Building, Mover: engine.Human, Split: engine.SplitReady},
			[]engine.Action{{Kind: engine.CreateTickets}, A(engine.Move, lane.Backlog)}},
		{"orthanc moved a split to Building: nothing", engine.Input{Lane: lane.Building, Mover: engine.Self, Split: engine.SplitReady}, nil},
		{"stranger moved a split to Building: ignore", engine.Input{Lane: lane.Building, Mover: engine.Stranger, Split: engine.SplitReady}, nil},
		{"human approves a split that can't be read: say so, to Plan Review", engine.Input{Lane: lane.Building, Mover: engine.Human, Split: engine.SplitUnreadable},
			[]engine.Action{P(engine.PostUnreadableSplit), A(engine.Move, lane.PlanReview)}},
		{"closed with a split in Building: to Done", engine.Input{Lane: lane.Building, Closed: true, Mover: engine.Human, Split: engine.SplitReady},
			[]engine.Action{A(engine.Move, lane.Done)}},

		// While a run is going.
		{"run going in its lane: wait", engine.Input{Lane: lane.Planning, Mover: engine.Self, Run: running(lane.Planning)}, nil},
		{"card dragged out mid-run: cancel", engine.Input{Lane: lane.Backlog, Mover: engine.Human, Run: running(lane.Planning)},
			[]engine.Action{cancel, P(engine.PostCancelled)}},
		{"card dragged to the other agent lane mid-run: cancel first", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: running(lane.Planning)},
			[]engine.Action{cancel, P(engine.PostCancelled)}},

		// Results.
		{"plan done: post plan, to Plan Review", engine.Input{Lane: lane.Planning, Mover: engine.Self, Run: finished(lane.Planning, result(agentrun.Plan, false))},
			[]engine.Action{P(engine.PostPlan), A(engine.Move, lane.PlanReview), retire}},
		{"planning returned a summary: treat as the plan", engine.Input{Lane: lane.Planning, Mover: engine.Self, Run: finished(lane.Planning, result(agentrun.Summary, false))},
			[]engine.Action{P(engine.PostPlan), A(engine.Move, lane.PlanReview), retire}},
		{"planning asked a question: block", engine.Input{Lane: lane.Planning, Mover: engine.Self, Run: finished(lane.Planning, result(agentrun.Question, false))},
			[]engine.Action{P(engine.PostQuestion), A(engine.Move, lane.Blocked), retire}},
		{"build pushed: open the PR, to PR Review", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: finished(lane.Building, result(agentrun.Summary, true))},
			[]engine.Action{P(engine.PostPR), A(engine.Move, lane.PRReview), retire}},
		{"build asked a question: block", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: finished(lane.Building, result(agentrun.Question, false))},
			[]engine.Action{P(engine.PostQuestion), A(engine.Move, lane.Blocked), retire}},
		{"build changed nothing: block with its summary", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: finished(lane.Building, result(agentrun.Summary, false))},
			[]engine.Action{P(engine.PostNoChanges), A(engine.Move, lane.Blocked), retire}},
		{"build changed nothing but its PR is open: back to PR Review", engine.Input{Lane: lane.Building, Mover: engine.Human, OpenPR: true, Run: finished(lane.Building, result(agentrun.Summary, false))},
			[]engine.Action{P(engine.PostPR), A(engine.Move, lane.PRReview), retire}},
		{"build asked a question with its PR open: still block", engine.Input{Lane: lane.Building, Mover: engine.Human, OpenPR: true, Run: finished(lane.Building, result(agentrun.Question, false))},
			[]engine.Action{P(engine.PostQuestion), A(engine.Move, lane.Blocked), retire}},
		{"build added nothing to work with no PR yet: open one", engine.Input{Lane: lane.Building, Mover: engine.Human, NeverPR: true, Run: finished(lane.Building, ahead(agentrun.Summary))},
			[]engine.Action{P(engine.PostPR), A(engine.Move, lane.PRReview), retire}},
		{"build added nothing to work whose PR is closed: block", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: finished(lane.Building, ahead(agentrun.Summary))},
			[]engine.Action{P(engine.PostNoChanges), A(engine.Move, lane.Blocked), retire}},
		{"build changed nothing and has no work or PR: block", engine.Input{Lane: lane.Building, Mover: engine.Human, NeverPR: true, Run: finished(lane.Building, result(agentrun.Summary, false))},
			[]engine.Action{P(engine.PostNoChanges), A(engine.Move, lane.Blocked), retire}},
		{"build asked a question on work with no PR yet: still block", engine.Input{Lane: lane.Building, Mover: engine.Human, NeverPR: true, Run: finished(lane.Building, ahead(agentrun.Question))},
			[]engine.Action{P(engine.PostQuestion), A(engine.Move, lane.Blocked), retire}},
		// Failures: retry once, then block.
		{"run failed, not yet retried: retry in the same lane", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: failed(lane.Building, "Error")},
			[]engine.Action{P(engine.PostRetry), retire, A(engine.Launch, lane.Building)}},
		{"planning run failed: retry planning", engine.Input{Lane: lane.Planning, Mover: engine.Self, Run: failed(lane.Planning, "Error")},
			[]engine.Action{P(engine.PostRetry), retire, A(engine.Launch, lane.Planning)}},
		{"run succeeded without an outcome: retry", engine.Input{Lane: lane.Planning, Mover: engine.Self, Run: finished(lane.Planning, nil)},
			[]engine.Action{P(engine.PostRetry), retire, A(engine.Launch, lane.Planning)}},
		{"run ended with no result: retry", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: finished(lane.Building, &agentrun.Outcome{})},
			[]engine.Action{P(engine.PostRetry), retire, A(engine.Launch, lane.Building)}},
		{"run reported an error: retry", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: finished(lane.Building, &agentrun.Outcome{Result: &agentrun.Result{Kind: agentrun.Summary}, Error: "push refused"})},
			[]engine.Action{P(engine.PostRetry), retire, A(engine.Launch, lane.Building)}},
		{"run failed again: block with the reason", engine.Input{Lane: lane.Building, Mover: engine.Human, Retried: true, Run: failed(lane.Building, "Error")},
			[]engine.Action{P(engine.PostFailure), A(engine.Move, lane.Blocked), retire}},
		{"no outcome again: block", engine.Input{Lane: lane.Planning, Mover: engine.Self, Retried: true, Run: finished(lane.Planning, nil)},
			[]engine.Action{P(engine.PostFailure), A(engine.Move, lane.Blocked), retire}},
		{"a question is never retried", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: finished(lane.Building, result(agentrun.Question, false))},
			[]engine.Action{P(engine.PostQuestion), A(engine.Move, lane.Blocked), retire}},
		{"result arrives after the human moved the card: comment only", engine.Input{Lane: lane.Backlog, Mover: engine.Human, Run: finished(lane.Planning, result(agentrun.Plan, false))},
			[]engine.Action{P(engine.PostLate), retire}},
		{"failure arrives after the human moved the card: comment only", engine.Input{Lane: lane.PlanReview, Mover: engine.Human, Run: failed(lane.Planning, "x")},
			[]engine.Action{P(engine.PostLate), retire}},
		{"failure after the human moved the card is not retried", engine.Input{Lane: lane.Backlog, Mover: engine.Human, Run: failed(lane.Building, "x")},
			[]engine.Action{P(engine.PostLate), retire}},

		// Timeouts: never retried, since a retry would get the same limit.
		{"build timed out: block at once", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: timedOut(lane.Building)},
			[]engine.Action{P(engine.PostTimeout), A(engine.Move, lane.Blocked), retire}},
		{"planning timed out: block at once", engine.Input{Lane: lane.Planning, Mover: engine.Self, Run: timedOut(lane.Planning)},
			[]engine.Action{P(engine.PostTimeout), A(engine.Move, lane.Blocked), retire}},
		{"timed out after a retried crash: still says it timed out", engine.Input{Lane: lane.Building, Mover: engine.Human, Retried: true, Run: timedOut(lane.Building)},
			[]engine.Action{P(engine.PostTimeout), A(engine.Move, lane.Blocked), retire}},
		{"timed out after the human moved the card: comment only", engine.Input{Lane: lane.Backlog, Mover: engine.Human, Run: timedOut(lane.Building)},
			[]engine.Action{P(engine.PostLate), retire}},

		// Refining: a proposal, and back to Backlog.
		{"human drags to Refining: refine", engine.Input{Lane: lane.Refining, Mover: engine.Human},
			[]engine.Action{A(engine.Launch, lane.Refining)}},
		{"stranger drags to Refining: ignore", engine.Input{Lane: lane.Refining, Mover: engine.Stranger}, nil},
		{"refinement done: post it, to Backlog", engine.Input{Lane: lane.Refining, Mover: engine.Human, Run: finished(lane.Refining, result(agentrun.Refinement, false))},
			[]engine.Action{P(engine.PostRefinement), A(engine.Move, lane.Backlog), retire}},
		{"refining asked a question: block", engine.Input{Lane: lane.Refining, Mover: engine.Human, Run: finished(lane.Refining, result(agentrun.Question, false))},
			[]engine.Action{P(engine.PostQuestion), A(engine.Move, lane.Blocked), retire}},
		{"refining failed: retry", engine.Input{Lane: lane.Refining, Mover: engine.Human, Run: failed(lane.Refining, "Error")},
			[]engine.Action{P(engine.PostRetry), retire, A(engine.Launch, lane.Refining)}},
		{"refining failed again: block", engine.Input{Lane: lane.Refining, Mover: engine.Human, Retried: true, Run: failed(lane.Refining, "Error")},
			[]engine.Action{P(engine.PostFailure), A(engine.Move, lane.Blocked), retire}},
		{"refining timed out: block at once", engine.Input{Lane: lane.Refining, Mover: engine.Human, Run: timedOut(lane.Refining)},
			[]engine.Action{P(engine.PostTimeout), A(engine.Move, lane.Blocked), retire}},
		{"card dragged out of Refining mid-run: cancel", engine.Input{Lane: lane.Backlog, Mover: engine.Human, Run: running(lane.Refining)},
			[]engine.Action{cancel, P(engine.PostCancelled)}},

		// A result of the wrong kind for the lane is a failure.
		{"refining returned a plan: retry", engine.Input{Lane: lane.Refining, Mover: engine.Human, Run: finished(lane.Refining, result(agentrun.Plan, false))},
			[]engine.Action{P(engine.PostRetry), retire, A(engine.Launch, lane.Refining)}},
		{"refining returned a summary again: block", engine.Input{Lane: lane.Refining, Mover: engine.Human, Retried: true, Run: finished(lane.Refining, result(agentrun.Summary, false))},
			[]engine.Action{P(engine.PostFailure), A(engine.Move, lane.Blocked), retire}},
		{"planning returned a refinement: retry", engine.Input{Lane: lane.Planning, Mover: engine.Self, Run: finished(lane.Planning, result(agentrun.Refinement, false))},
			[]engine.Action{P(engine.PostRetry), retire, A(engine.Launch, lane.Planning)}},
		{"building returned a refinement: retry", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: finished(lane.Building, result(agentrun.Refinement, true))},
			[]engine.Action{P(engine.PostRetry), retire, A(engine.Launch, lane.Building)}},
		{"building returned tickets: retry", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: finished(lane.Building, result(agentrun.Tickets, true))},
			[]engine.Action{P(engine.PostRetry), retire, A(engine.Launch, lane.Building)}},
		{"refining returned tickets: retry", engine.Input{Lane: lane.Refining, Mover: engine.Human, Run: finished(lane.Refining, result(agentrun.Tickets, false))},
			[]engine.Action{P(engine.PostRetry), retire, A(engine.Launch, lane.Refining)}},

		// Usage limit: a hold, never a failure.
		{"usage limit, first seen: say so and record the hold", engine.Input{Lane: lane.Building, Mover: engine.Human, Now: t0, Run: held(lane.Building, nil)},
			[]engine.Action{P(engine.PostHeld), hold}},
		{"usage limit, back-off not over: wait", engine.Input{Lane: lane.Building, Mover: engine.Human, Now: t0, Run: held(lane.Building, ptrTime(t0.Add(time.Minute)))}, nil},
		{"usage limit, back-off over: discard the Job and launch again", engine.Input{Lane: lane.Building, Mover: engine.Human, Now: t0, Run: held(lane.Building, ptrTime(t0))},
			[]engine.Action{retire, A(engine.Launch, lane.Building)}},
		{"usage limit, card moved away: just discard", engine.Input{Lane: lane.Backlog, Mover: engine.Human, Now: t0, Run: held(lane.Building, nil)},
			[]engine.Action{retire}},
		{"usage limit, card moved away mid-hold: just discard", engine.Input{Lane: lane.PlanReview, Mover: engine.Human, Now: t0, Run: held(lane.Planning, ptrTime(t0.Add(time.Hour)))},
			[]engine.Action{retire}},
		{"usage limit, card moved away, work pushed: say so", engine.Input{Lane: lane.Backlog, Mover: engine.Human, Now: t0, Run: heldPushed(nil)},
			[]engine.Action{P(engine.PostLateHeld), retire}},
		{"usage limit, card moved away mid-hold, work pushed: already said", engine.Input{Lane: lane.Backlog, Mover: engine.Human, Now: t0, Run: heldPushed(ptrTime(t0.Add(time.Hour)))},
			[]engine.Action{retire}},
		{"usage limit with work pushed: still a hold", engine.Input{Lane: lane.Building, Mover: engine.Human, Now: t0, Run: heldPushed(nil)},
			[]engine.Action{P(engine.PostHeld), hold}},
		{"usage limit, push refused: still a hold", engine.Input{Lane: lane.Building, Mover: engine.Human, Now: t0,
			Run: &runner.State{ID: "r1", Lane: lane.Building, Phase: runner.Failed, Reason: "refused", Outcome: &agentrun.Outcome{UsageLimit: true, Error: "refused"}}},
			[]engine.Action{P(engine.PostHeld), hold}},

		// Blocked is how a human parks an issue.
		{"human drags to Blocked, no run: nothing", engine.Input{Lane: lane.Blocked, Mover: engine.Human}, nil},
		{"human drags to Blocked mid-run: cancel", engine.Input{Lane: lane.Blocked, Mover: engine.Human, Run: running(lane.Building)},
			[]engine.Action{cancel, P(engine.PostCancelled)}},
		{"result arrives while parked in Blocked: comment only", engine.Input{Lane: lane.Blocked, Mover: engine.Human, Run: finished(lane.Planning, result(agentrun.Plan, false))},
			[]engine.Action{P(engine.PostLate), retire}},
		{"usage limit hold, card parked in Blocked: just discard", engine.Input{Lane: lane.Blocked, Mover: engine.Human, Now: t0, Run: held(lane.Building, nil)},
			[]engine.Action{retire}},
		{"human drags from Blocked to Building: build", engine.Input{Lane: lane.Building, Mover: engine.Human},
			[]engine.Action{A(engine.Launch, lane.Building)}},

		// Closing.
		{"closed issue: to Done", engine.Input{Lane: lane.PRReview, Closed: true, Mover: engine.Human},
			[]engine.Action{A(engine.Move, lane.Done)}},
		{"closed issue mid-run: cancel, to Done", engine.Input{Lane: lane.Building, Closed: true, Mover: engine.Human, Run: running(lane.Building)},
			[]engine.Action{cancel, A(engine.Move, lane.Done)}},
		{"closed issue with a finished run: discard it, to Done", engine.Input{Lane: lane.Building, Closed: true, Mover: engine.Human, Run: finished(lane.Building, result(agentrun.Summary, true))},
			[]engine.Action{retire, A(engine.Move, lane.Done)}},
		{"closed issue already in Done: nothing", engine.Input{Lane: lane.Done, Closed: true, Mover: engine.Human}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := engine.Decide(tc.in)
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("Decide(%+v)\n got  %v\n want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestMoverOf(t *testing.T) {
	const name = "orthanc-petebeegle-labs"
	bot := func(login string) *gh.Move { return &gh.Move{Actor: gh.Account{Login: login, Bot: true}} }
	person := func(login string) *gh.Move { return &gh.Move{Actor: gh.Account{Login: login}} }
	for what, tc := range map[string]struct {
		move  *gh.Move
		allow []string
		want  engine.Mover
	}{
		"no move":                           {nil, nil, engine.Nobody},
		"a deleted user":                    {person(""), nil, engine.Nobody},
		"an allowlisted person":             {person("petebeegle"), []string{"petebeegle"}, engine.Human},
		"a stranger":                        {person("stranger"), []string{"petebeegle"}, engine.Stranger},
		"the App, as GraphQL names it":      {bot(name), nil, engine.Self},
		"the App, as REST names it":         {bot(name + "[bot]"), nil, engine.Self},
		"the App, on the allowlist":         {bot(name), []string{name}, engine.Self},
		"another bot":                       {bot("renovate"), nil, engine.Stranger},
		"a person with the App's name":      {person(name), []string{"petebeegle"}, engine.Stranger},
		"an allowlisted one with that name": {person(name), []string{name}, engine.Human},
	} {
		t.Run(what, func(t *testing.T) {
			if got := engine.MoverOf(tc.move, name+"[bot]", trust.New(tc.allow).Allows); got != tc.want {
				t.Errorf("MoverOf = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBranchName(t *testing.T) {
	cases := map[string]string{
		"Add the thing":                 "orthanc/7-add-the-thing",
		"Fix: 50%   of *weird* chars!!": "orthanc/7-fix-50-of-weird-chars",
		"A very long title that keeps going and going well past forty characters": "orthanc/7-a-very-long-title-that-keeps-going-and",
		"!!!": "orthanc/7",
	}
	for title, want := range cases {
		if got := engine.BranchName(7, title); got != want {
			t.Errorf("BranchName(%q) = %q, want %q", title, got, want)
		}
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// held is a finished run that hit the usage limit.
func held(l lane.Lane, retryAt *time.Time) *runner.State {
	return &runner.State{ID: "r1", Lane: l, Phase: runner.Succeeded, RetryAt: retryAt, Outcome: &agentrun.Outcome{UsageLimit: true}}
}

// heldPushed is a held build that pushed its unfinished work.
func heldPushed(retryAt *time.Time) *runner.State {
	st := held(lane.Building, retryAt)
	st.Outcome.Pushed = true
	return st
}

// ahead is the outcome of a build that added nothing to a branch with work.
func ahead(kind agentrun.Kind) *agentrun.Outcome {
	o := result(kind, false)
	o.Ahead = true
	return o
}

func TestAHeldRunIsNeverAFailure(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	for _, retry := range []*time.Time{nil, ptrTime(t0.Add(-time.Hour)), ptrTime(t0), ptrTime(t0.Add(time.Hour))} {
		for _, l := range []lane.Lane{lane.Planning, lane.Building, lane.Backlog} {
			for _, a := range engine.Decide(engine.Input{Lane: l, Mover: engine.Human, Now: t0, Run: held(lane.Building, retry)}) {
				if a.Kind == engine.Post && (a.Post == engine.PostFailure || a.Post == engine.PostLate) || a.Kind == engine.Move {
					t.Errorf("lane %s retry %v: got %v", l, retry, a)
				}
			}
		}
	}
}
