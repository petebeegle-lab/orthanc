package engine_test

import (
	"fmt"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/engine"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/runner"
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

func result(kind agentrun.Kind, pushed bool) *agentrun.Outcome {
	return &agentrun.Outcome{Result: &agentrun.Result{Kind: kind, Body: "body"}, Pushed: pushed}
}

func TestDecide(t *testing.T) {
	A := func(k engine.ActionKind, l lane.Lane) engine.Action { return engine.Action{Kind: k, Lane: l} }
	P := func(p engine.PostKind) engine.Action { return engine.Action{Kind: engine.Post, Post: p} }
	del := engine.Action{Kind: engine.DeleteRun}
	cancel := engine.Action{Kind: engine.CancelRun}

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

		// While a run is going.
		{"run going in its lane: wait", engine.Input{Lane: lane.Planning, Mover: engine.Self, Run: running(lane.Planning)}, nil},
		{"card dragged out mid-run: cancel", engine.Input{Lane: lane.Backlog, Mover: engine.Human, Run: running(lane.Planning)},
			[]engine.Action{cancel, P(engine.PostCancelled)}},
		{"card dragged to the other agent lane mid-run: cancel first", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: running(lane.Planning)},
			[]engine.Action{cancel, P(engine.PostCancelled)}},

		// Results.
		{"plan done: post plan, to Plan Review", engine.Input{Lane: lane.Planning, Mover: engine.Self, Run: finished(lane.Planning, result(agentrun.Plan, false))},
			[]engine.Action{P(engine.PostPlan), A(engine.Move, lane.PlanReview), del}},
		{"planning returned a summary: treat as the plan", engine.Input{Lane: lane.Planning, Mover: engine.Self, Run: finished(lane.Planning, result(agentrun.Summary, false))},
			[]engine.Action{P(engine.PostPlan), A(engine.Move, lane.PlanReview), del}},
		{"planning asked a question: block", engine.Input{Lane: lane.Planning, Mover: engine.Self, Run: finished(lane.Planning, result(agentrun.Question, false))},
			[]engine.Action{P(engine.PostQuestion), A(engine.Move, lane.Blocked), del}},
		{"build pushed: open the PR, to PR Review", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: finished(lane.Building, result(agentrun.Summary, true))},
			[]engine.Action{P(engine.PostPR), A(engine.Move, lane.PRReview), del}},
		{"build asked a question: block", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: finished(lane.Building, result(agentrun.Question, false))},
			[]engine.Action{P(engine.PostQuestion), A(engine.Move, lane.Blocked), del}},
		{"build changed nothing: block with its summary", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: finished(lane.Building, result(agentrun.Summary, false))},
			[]engine.Action{P(engine.PostNoChanges), A(engine.Move, lane.Blocked), del}},
		// Failures: retry once, then block.
		{"run failed, not yet retried: retry in the same lane", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: failed(lane.Building, "DeadlineExceeded")},
			[]engine.Action{P(engine.PostRetry), del, A(engine.Launch, lane.Building)}},
		{"planning run failed: retry planning", engine.Input{Lane: lane.Planning, Mover: engine.Self, Run: failed(lane.Planning, "Error")},
			[]engine.Action{P(engine.PostRetry), del, A(engine.Launch, lane.Planning)}},
		{"run succeeded without an outcome: retry", engine.Input{Lane: lane.Planning, Mover: engine.Self, Run: finished(lane.Planning, nil)},
			[]engine.Action{P(engine.PostRetry), del, A(engine.Launch, lane.Planning)}},
		{"run ended with no result: retry", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: finished(lane.Building, &agentrun.Outcome{})},
			[]engine.Action{P(engine.PostRetry), del, A(engine.Launch, lane.Building)}},
		{"run reported an error: retry", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: finished(lane.Building, &agentrun.Outcome{Result: &agentrun.Result{Kind: agentrun.Summary}, Error: "push refused"})},
			[]engine.Action{P(engine.PostRetry), del, A(engine.Launch, lane.Building)}},
		{"run failed again: block with the reason", engine.Input{Lane: lane.Building, Mover: engine.Human, Retried: true, Run: failed(lane.Building, "DeadlineExceeded")},
			[]engine.Action{P(engine.PostFailure), A(engine.Move, lane.Blocked), del}},
		{"no outcome again: block", engine.Input{Lane: lane.Planning, Mover: engine.Self, Retried: true, Run: finished(lane.Planning, nil)},
			[]engine.Action{P(engine.PostFailure), A(engine.Move, lane.Blocked), del}},
		{"a question is never retried", engine.Input{Lane: lane.Building, Mover: engine.Human, Run: finished(lane.Building, result(agentrun.Question, false))},
			[]engine.Action{P(engine.PostQuestion), A(engine.Move, lane.Blocked), del}},
		{"result arrives after the human moved the card: comment only", engine.Input{Lane: lane.Backlog, Mover: engine.Human, Run: finished(lane.Planning, result(agentrun.Plan, false))},
			[]engine.Action{P(engine.PostLate), del}},
		{"failure arrives after the human moved the card: comment only", engine.Input{Lane: lane.PlanReview, Mover: engine.Human, Run: failed(lane.Planning, "x")},
			[]engine.Action{P(engine.PostLate), del}},
		{"failure after the human moved the card is not retried", engine.Input{Lane: lane.Backlog, Mover: engine.Human, Run: failed(lane.Building, "x")},
			[]engine.Action{P(engine.PostLate), del}},

		// Closing.
		{"closed issue: to Done", engine.Input{Lane: lane.PRReview, Closed: true, Mover: engine.Human},
			[]engine.Action{A(engine.Move, lane.Done)}},
		{"closed issue mid-run: cancel, to Done", engine.Input{Lane: lane.Building, Closed: true, Mover: engine.Human, Run: running(lane.Building)},
			[]engine.Action{cancel, A(engine.Move, lane.Done)}},
		{"closed issue with a finished run: discard it, to Done", engine.Input{Lane: lane.Building, Closed: true, Mover: engine.Human, Run: finished(lane.Building, result(agentrun.Summary, true))},
			[]engine.Action{del, A(engine.Move, lane.Done)}},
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
	allow := func(login string) bool { return login == "petebeegle" }
	cases := map[string]engine.Mover{
		"":                             engine.Nobody,
		"petebeegle":                   engine.Human,
		"stranger":                     engine.Stranger,
		"orthanc-petebeegle-labs":      engine.Self, // GraphQL gives bot logins without [bot]
		"orthanc-petebeegle-labs[bot]": engine.Self,
	}
	for actor, want := range cases {
		if got := engine.MoverOf(actor, actor != "", "orthanc-petebeegle-labs[bot]", allow); got != want {
			t.Errorf("MoverOf(%q) = %v, want %v", actor, got, want)
		}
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
