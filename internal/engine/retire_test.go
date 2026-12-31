package engine_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/lane"
)

func TestAFinishedRunIsRetiredAndARunningOneIsDeleted(t *testing.T) {
	summary := outcome(agentrun.Summary, "Done.", true)
	for name, tc := range map[string]struct {
		end      func(w *world) // from a running Building run
		deleted  bool
		launched int
	}{
		"result":  {func(w *world) { w.runs.finish("run1", summary) }, false, 1},
		"failure": {func(w *world) { w.runs.fail("run1", "crash") }, false, 2},
		"timeout": {func(w *world) { w.runs.timeOut("run1") }, false, 1},
		"late result": {func(w *world) {
			w.runs.finish("run1", summary)
			w.at(lane.Backlog, "petebeegle")
		}, false, 1},
		"issue closed after the run": {func(w *world) {
			w.runs.finish("run1", summary)
			w.card.Issue.State = "CLOSED"
		}, false, 1},
		"relaunch after a hold": {func(w *world) {
			w.runs.finish("run1", &agentrun.Outcome{UsageLimit: true})
			past := time.Now().Add(-time.Minute)
			w.runs.states["run1"].RetryAt = &past
		}, false, 2},
		"card moved mid-run":   {func(w *world) { w.at(lane.Backlog, "petebeegle") }, true, 1},
		"issue closed mid-run": {func(w *world) { w.card.Issue.State = "CLOSED" }, true, 1},
	} {
		t.Run(name, func(t *testing.T) {
			w, m := metricsWorld(t)
			w.eng.Now = nil
			w.at(lane.Building, "petebeegle")
			w.poll()
			tc.end(w)
			w.poll()
			w.poll()

			retired, deleted := []string{"run1"}, []string(nil)
			if tc.deleted {
				retired, deleted = nil, []string{"run1"}
			}
			if !slices.Equal(w.runs.retired, retired) || !slices.Equal(w.runs.deleted, deleted) {
				t.Errorf("retired %v and deleted %v, want %v and %v", w.runs.retired, w.runs.deleted, retired, deleted)
			}
			if len(m.finished) != 1 || len(w.runs.launched) != tc.launched {
				t.Errorf("counted %+v, launched %d; want one count and %d launches", m.finished, len(w.runs.launched), tc.launched)
			}
		})
	}
}

func TestAFailedRetireIsTriedAgainAndTheRunCountedOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		lane lane.Lane
		end  func(w *world)
		says string // in the comment that may be posted only once; empty for a plan
	}{
		// After the move, the next poll takes a plan for a late result and posts it
		// again: its comment has no run marker. Only the count is checked.
		"plan":            {lane.Planning, func(w *world) { w.runs.finish("run1", outcome(agentrun.Plan, "1. Do it.", false)) }, ""},
		"timeout":         {lane.Building, func(w *world) { w.runs.timeOut("run1") }, "timed out after"},
		"question":        {lane.Building, func(w *world) { w.runs.finish("run1", outcome(agentrun.Question, "Which one?", false)) }, "Which one?"},
		"retried failure": {lane.Building, func(w *world) { w.runs.fail("run1", "pod crashed") }, "pod crashed"},
	} {
		t.Run(name, func(t *testing.T) {
			w, m := metricsWorld(t)
			w.at(tc.lane, "petebeegle")
			w.poll()
			tc.end(w)
			w.runs.retireErr = errors.New("api down")
			w.poll()
			if len(m.finished) != 0 || len(w.runs.launched) != 1 {
				t.Fatalf("counted %+v and launched %d although the run was not retired", m.finished, len(w.runs.launched))
			}
			w.runs.retireErr = nil
			w.poll()
			w.poll()
			if len(m.finished) != 1 || !slices.Equal(w.runs.retired, []string{"run1"}) {
				t.Errorf("counted %+v, retired %v; want run1 once", m.finished, w.runs.retired)
			}
			if n := strings.Count(w.gh.bodies(7), tc.says); tc.says != "" && n != 1 {
				t.Errorf("posted %q %d times, want once:\n%s", tc.says, n, w.gh.bodies(7))
			}
		})
	}
}

func TestAFinishedRetroIsRetiredAndTheNextStartsAtOnce(t *testing.T) {
	w := newRetroWorld(t)
	w.limit = 1
	w.done(9, 30)
	w.poll()
	w.wantRetros(7)
	w.runs.finish("run1", outcome(agentrun.Summary, "Learned.", true))
	w.poll()
	w.wantRetros(7, 9)
	if !slices.Equal(w.runs.retired, []string{"run1"}) || len(w.runs.deleted) != 0 {
		t.Errorf("retired %v, deleted %v; want the finished retro retired", w.runs.retired, w.runs.deleted)
	}
}

func TestAHeldRetroIsRetiredWhenItsHoldEnds(t *testing.T) {
	w := newRetroWorld(t)
	w.poll()
	w.runs.finish("run1", &agentrun.Outcome{UsageLimit: true})
	w.poll()
	w.now = w.runs.holds[0].Add(time.Minute)
	w.poll()
	w.wantRetros(7, 7)
	if !slices.Equal(w.runs.retired, []string{"run1"}) || len(w.runs.deleted) != 0 {
		t.Errorf("retired %v, deleted %v; want the held retro retired", w.runs.retired, w.runs.deleted)
	}
}
