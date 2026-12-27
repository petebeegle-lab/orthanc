package engine_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

func wantNone(t *testing.T, text string, unwanted ...string) {
	t.Helper()
	for _, s := range unwanted {
		if strings.Contains(text, s) {
			t.Errorf("holds %q:\n%s", s, text)
		}
	}
}

func TestACardIsRefinedAndGoesBackToBacklog(t *testing.T) {
	w := newWorld(t)
	r := w.start(lane.Refining)
	if r.Lane != lane.Refining || r.Push || r.Model != "claude-opus-5-6" || r.Effort != "medium" || r.Deadline != 45*time.Minute {
		t.Errorf("refining run = %+v", r)
	}
	wantAll(t, r.Context["issue.md"], "Please add the thing.")

	w.gh.moveErr = errors.New("no move") // so the next poll posts again
	w.end(r, agentrun.Refinement, "**Verdict: ready to plan**", lane.Refining)
	w.gh.moveErr = nil
	w.poll()

	if w.card.Lane != string(lane.Backlog) || len(w.gh.comments[7]) != 1 {
		t.Fatalf("lane %q, %d comments; want Backlog and the proposal once", w.card.Lane, len(w.gh.comments[7]))
	}
	wantAll(t, w.lastComment().Body, "**Verdict: ready to plan**", "drag the card to **Ready**", "drag the card back to **Refining**", "Logs")
	w.poll()
	if len(w.runs.launched) != 1 {
		t.Errorf("the card in Backlog started another run")
	}
}

func TestAStrangersMoveToRefiningStartsNothing(t *testing.T) {
	w := newWorld(t)
	w.at(lane.Refining, "stranger")
	w.poll()
	if len(w.runs.launched) != 0 {
		t.Errorf("launched %+v", w.runs.launched)
	}
}

func TestDraggingACardOutOfRefiningCancelsTheRun(t *testing.T) {
	w := newWorld(t)
	w.start(lane.Refining)
	w.at(lane.Backlog, "petebeegle")
	w.poll()
	if len(w.runs.deleted) != 1 || w.card.Lane != string(lane.Backlog) {
		t.Errorf("deleted %v, lane %q", w.runs.deleted, w.card.Lane)
	}
	wantAll(t, w.lastComment().Body, "Stopped the refining run")
}

func TestAWrongKindOfResultIsNamedInTheFailure(t *testing.T) {
	for _, tc := range []struct {
		lane lane.Lane
		kind agentrun.Kind
	}{{lane.Refining, agentrun.Plan}, {lane.Planning, agentrun.Refinement}, {lane.Building, agentrun.Refinement}} {
		t.Run(string(tc.lane), func(t *testing.T) {
			w, m := metricsWorld(t)
			w.start(tc.lane)
			w.runs.finish("run1", outcome(tc.kind, "Misplaced text.", false))
			w.poll()
			wantAll(t, w.lastComment().Body, "a result of the wrong kind", string(tc.kind), "Retrying once")
			if len(m.finished) != 1 || m.finished[0].Outcome != "failed" {
				t.Errorf("finished = %+v, want one failed", m.finished)
			}

			w.runs.finish("run2", outcome(tc.kind, "Misplaced text.", false))
			w.poll()
			if w.card.Lane != string(lane.Blocked) || len(w.runs.launched) != 2 {
				t.Errorf("lane %q after %d runs, want Blocked after 2", w.card.Lane, len(w.runs.launched))
			}
		})
	}
	t.Run("late", func(t *testing.T) {
		w := newWorld(t)
		w.start(lane.Refining)
		w.runs.finish("run1", outcome(agentrun.Plan, "Misplaced text.", false))
		w.at(lane.Backlog, "petebeegle")
		w.poll()
		wantAll(t, w.lastComment().Body, "It failed", "wrong kind")
	})
}

func TestARefiningTimeoutPointsBackAtRefining(t *testing.T) {
	w := newWorld(t)
	w.start(lane.Refining)
	w.runs.timeOut("run1")
	w.poll()
	if w.card.Lane != string(lane.Blocked) {
		t.Errorf("lane = %q", w.card.Lane)
	}
	wantAll(t, w.lastComment().Body, "The refining run timed out", "**Refining**", "**Ready**")
	wantNone(t, w.lastComment().Body, "**Planning**")
}

// refined ends a Refining run with text as its proposal.
func (w *world) refined(text string) {
	w.t.Helper()
	w.end(w.start(lane.Refining), agentrun.Refinement, text, lane.Backlog)
}

func TestTheLastProposalReachesTheNextRefiningRun(t *testing.T) {
	w := newWorld(t)
	w.refined("The first proposal.")
	w.refined("The second proposal.\n\n1. One\n2. Two\n3. Three")
	w.lastComment().CreatedAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	w.gh.human(7, "petebeegle", "drop item 3")

	r := w.start(lane.Refining)

	want := "Posted by an earlier Refining run at 2026-01-02T03:04:05Z:\n\nThe second proposal.\n\n1. One\n2. Two\n3. Three\n"
	if got := r.Context["refinement.md"]; got != want {
		t.Errorf("refinement.md = %q, want %q", got, want)
	}
	wantAll(t, r.Context["issue.md"], "drop item 3")
	wantNone(t, r.Context["issue.md"], "second proposal")
	wantAll(t, r.Prompt, "/context/refinement.md", "are feedback on it", "the description wins", "whole revised proposal", "dropped on purpose")
}

func TestALateProposalReachesTheNextRefiningRun(t *testing.T) {
	w := newWorld(t)
	w.start(lane.Refining)
	w.runs.finish("run1", outcome(agentrun.Refinement, "A late proposal.", false))
	w.at(lane.Ready, "stranger") // starts nothing, so only the late result is handled
	w.poll()
	wantAll(t, w.lastComment().Body, "after the card moved to **Ready**")

	if got := w.start(lane.Refining).Context["refinement.md"]; !strings.HasSuffix(got, ":\n\nA late proposal.\n") {
		t.Errorf("refinement.md = %q, want the late proposal alone", got)
	}
}

func TestAProposalComesBackWhole(t *testing.T) {
	for name, text := range map[string]string{
		"rules":      "One.\n\n---\n\nTwo.\n\n---",
		"the footer": "Post:\n\n---\nTo use it, copy what you want into the issue's description and drag the card to **Ready**\n\nLogs: Job `x`",
		"markers": strings.Join([]string{
			marker.MustEncode("refinement-end", struct{}{}),
			marker.MustEncode("refinement", map[string]string{"run": "x"}),
			marker.MustEncode("plan", map[string]string{"run": "x"}),
			marker.MustEncode("question", map[string]string{"lane": "Refining"}),
			"After.",
		}, "\n"),
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.refined(text)
			r := w.start(lane.Refining)
			want := strings.ReplaceAll(text, "<!--", "&lt;!--")
			if got := r.Context["refinement.md"]; !strings.HasSuffix(got, "Z:\n\n"+want+"\n") {
				t.Errorf("refinement.md = %q, want it to end with %q", got, want)
			}
			noQuestion(t, r)
			if plan, ok := r.Context["plan.md"]; ok {
				t.Errorf("the proposal was read as a plan: %q", plan)
			}
		})
	}
}

func TestAnEditedProposalIsStillGiven(t *testing.T) {
	end := marker.MustEncode("refinement-end", struct{}{})
	for name, edit := range map[string]func(string) string{
		"saved with CRLF":    func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") },
		"end marker removed": func(s string) string { return strings.ReplaceAll(s, end, "") },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.refined("One.\n\nTwo.")
			before := w.lastComment().Body
			w.lastComment().Body = edit(before)
			if w.lastComment().Body == before {
				t.Fatal("the edit changed nothing")
			}
			wantAll(t, w.start(lane.Refining).Context["refinement.md"], "Z:\n\nOne.\n\nTwo.\n")
		})
	}
}

func noProposal(t *testing.T, r runner.Run) {
	t.Helper()
	if got, ok := r.Context["refinement.md"]; ok {
		t.Errorf("the %s run was given a proposal: %q", r.Lane, got)
	}
	wantNone(t, r.Prompt, "refinement.md")
}

func TestACopiedProposalCommentIsIgnored(t *testing.T) {
	w := newWorld(t)
	w.refined("The proposal.")
	body := w.lastComment().Body
	w.gh.comments[7] = nil
	w.gh.human(7, "stranger", body)
	w.gh.human(7, "petebeegle", body)

	noProposal(t, w.start(lane.Refining))
}

// Work on orthanc itself writes plans that quote its markers. A plan isn't
// escaped, so it is told from a proposal by the marker it ends with.
func TestAProposalQuotedInAPlanIsNotAProposal(t *testing.T) {
	quoted := "Like this: " + marker.MustEncode("refinement", map[string]string{"run": "x"}) + "\nQuoted.\n" + marker.MustEncode("refinement-end", struct{}{})
	w := newWorld(t)
	w.end(w.start(lane.Planning), agentrun.Plan, quoted, lane.PlanReview)
	noProposal(t, w.start(lane.Refining))

	w = newWorld(t)
	w.refined("The real one.")
	w.end(w.start(lane.Planning), agentrun.Plan, quoted, lane.PlanReview)
	wantAll(t, w.start(lane.Refining).Context["refinement.md"], "The real one.")
}

func TestRefiningGetsAnOldPlanMarkedAsPossiblyOutOfDate(t *testing.T) {
	w := newWorld(t)
	w.end(w.start(lane.Planning), agentrun.Plan, "1. The old way.", lane.PlanReview)
	r := w.start(lane.Refining)
	if got := r.Context["plan.md"]; got != "1. The old way." {
		t.Errorf("plan.md = %q", got)
	}
	wantAll(t, r.Prompt, "/context/plan.md", "may be out of date", "never have been approved")
	noProposal(t, r)
}

func TestAFirstRefiningRunHearsOfNoOldTexts(t *testing.T) {
	r := newWorld(t).start(lane.Refining)
	noProposal(t, r)
	noQuestion(t, r)
	wantNone(t, r.Prompt, "plan.md")
}

func TestOtherLanesNeverSeeTheProposal(t *testing.T) {
	for _, l := range []lane.Lane{lane.Planning, lane.Building} {
		w := newWorld(t)
		w.refined("UNIQUE-PROPOSAL")
		r := w.start(l)
		noProposal(t, r)
		for name, text := range r.Context {
			if name == "issues.md" || name == "milestones.md" || strings.Contains(text, "UNIQUE-PROPOSAL") {
				t.Errorf("the %s run was given %s: %s", l, name, text)
			}
		}
	}
}

func TestARefiningQuestionReachesTheNextRunUntilAProposalClosesIt(t *testing.T) {
	w := newWorld(t)
	w.end(w.start(lane.Refining), agentrun.Question, "Which thing?", lane.Blocked)
	w.gh.human(7, "petebeegle", "The second.")

	r := w.start(lane.Refining)
	wantAll(t, r.Context["question.md"], "Which thing?", "earlier Refining run")
	wantAll(t, r.Prompt, "/context/question.md", "are the answer", "don't make one up")
	w.end(r, agentrun.Refinement, "The proposal.", lane.Backlog)

	noQuestion(t, w.start(lane.Refining))
}
