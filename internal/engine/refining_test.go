package engine_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/lane"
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
