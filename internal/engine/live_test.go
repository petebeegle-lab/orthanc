package engine_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/engine"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/metrics"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// What charts/orthanc/dashboards/live.json reads from the controller: the
// active runs it reports on each poll, and the line it logs when a run ends.

func TestEachPollReportsTheUnfinishedRuns(t *testing.T) {
	w := newWorld(t)
	m := &fakeMetrics{}
	e := w.engine(9)
	e.Metrics = m
	started := t0.Add(2 * time.Minute)
	for id, st := range map[string]runner.State{
		"a": {Issue: 1, Lane: lane.Refining, Phase: runner.Running, Started: started, Deadline: 30 * time.Minute},
		"b": {Issue: 2, Lane: lane.Planning, Phase: runner.Pending, Deadline: 45 * time.Minute}, // not started yet
		"c": {Issue: 3, Lane: lane.Building, Phase: runner.Running, Started: started},           // no time limit
		"d": {Issue: 4, Lane: lane.Retro, Phase: runner.Running, Started: started, Deadline: 45 * time.Minute},
		"e": {Issue: 5, Lane: lane.Building, Phase: runner.Failed, Started: started, Deadline: 45 * time.Minute},
		"f": {Issue: 6, Lane: lane.Building, Phase: runner.Succeeded, Started: started, Deadline: 45 * time.Minute},
	} {
		st.ID, st.Repo, st.Created = id, repo, t0
		w.runs.states[id] = &st
	}

	w.observe(e)

	want := []metrics.ActiveRun{
		{Repo: repo, Issue: 1, Lane: lane.Refining, Job: "orthanc-1-a", Started: started, Deadline: started.Add(30 * time.Minute)},
		{Repo: repo, Issue: 2, Lane: lane.Planning, Job: "orthanc-2-b", Started: t0, Deadline: t0.Add(45 * time.Minute)},
		{Repo: repo, Issue: 3, Lane: lane.Building, Job: "orthanc-3-c", Started: started},
		{Repo: repo, Issue: 4, Lane: lane.Retro, Job: "orthanc-4-d", Started: started, Deadline: started.Add(45 * time.Minute)},
	}
	if len(m.active) != 1 {
		t.Fatalf("%d reports in one poll, want 1", len(m.active))
	}
	got := m.active[0]
	slices.SortFunc(got, func(a, b metrics.ActiveRun) int { return a.Issue - b.Issue })
	if !reflect.DeepEqual(got, want) {
		t.Errorf("active = %+v\nwant     %+v", got, want)
	}

	clear(w.runs.states)
	w.observe(e)
	if len(m.active) != 2 || len(m.active[1]) != 0 {
		t.Errorf("reports = %+v, want an empty one once every run has gone", m.active)
	}
}

// jsonLog makes the engine log as the controller does.
func (w *world) jsonLog() {
	w.log = &bytes.Buffer{}
	w.eng.Log = slog.New(slog.NewJSONHandler(w.log, nil))
}

type outcomeLine struct {
	Job     string `json:"job_name"`
	Lane    string `json:"lane"`
	Outcome string `json:"outcome"`
}

// outcomeLines are the lines in a JSON log that say a run finished.
func outcomeLines(t *testing.T, log string) (raw []string, lines []outcomeLine) {
	t.Helper()
	for l := range strings.Lines(log) {
		var msg struct {
			Msg string `json:"msg"`
			outcomeLine
		}
		if err := json.Unmarshal([]byte(l), &msg); err != nil {
			t.Fatalf("%v in %q", err, l)
		}
		if msg.Msg == "run finished" {
			raw, lines = append(raw, l), append(lines, msg.outcomeLine)
		}
	}
	return raw, lines
}

func TestAFinishedRunIsLoggedOnceWithTheMetricsOutcome(t *testing.T) {
	for name, tc := range map[string]struct {
		lane lane.Lane
		end  func(w *world)
		want outcomeLine
	}{
		"refinement": {lane.Refining, func(w *world) { w.runs.finish("run1", outcome(agentrun.Refinement, planted, false)) }, outcomeLine{"orthanc-7-run1", "refining", "refinement"}},
		"plan":       {lane.Planning, func(w *world) { w.runs.finish("run1", outcome(agentrun.Plan, planted, false)) }, outcomeLine{"orthanc-7-run1", "planning", "plan"}},
		"summary":    {lane.Building, func(w *world) { w.runs.finish("run1", outcome(agentrun.Summary, planted, true)) }, outcomeLine{"orthanc-7-run1", "building", "summary"}},
		"failure":    {lane.Building, func(w *world) { w.runs.fail("run1", planted) }, outcomeLine{"orthanc-7-run1", "building", "failed"}},
		"cancelled":  {lane.Building, func(w *world) { w.at(lane.Blocked, "petebeegle") }, outcomeLine{"orthanc-7-run1", "building", "cancelled"}},
	} {
		t.Run(name, func(t *testing.T) {
			w, m := metricsWorld(t)
			w.jsonLog()
			w.at(tc.lane, "petebeegle")
			w.poll()
			tc.end(w)

			w.runs.cancelErr, w.runs.retireErr = errors.New("api down"), errors.New("api down")
			w.poll()
			if _, lines := outcomeLines(t, w.log.String()); len(lines) != 0 {
				t.Fatalf("logged %+v although the Job was neither retired nor deleted", lines)
			}
			w.runs.cancelErr, w.runs.retireErr = nil, nil
			w.poll()
			w.poll()

			raw, lines := outcomeLines(t, w.log.String())
			if len(lines) != 1 || lines[0] != tc.want {
				t.Fatalf("logged %+v, want one %+v", lines, tc.want)
			}
			if len(m.finished) != 1 || m.finished[0].Outcome != lines[0].Outcome {
				t.Errorf("the metric has %+v, the log %q", m.finished, lines[0].Outcome)
			}
			if strings.Contains(raw[0], planted) {
				t.Errorf("the agent's text is in the line: %s", raw[0])
			}
		})
	}
}

func TestAHeldRunIsLoggedAsAUsageLimit(t *testing.T) {
	w := newWorld(t)
	w.jsonLog()
	retry := t0.Add(-time.Minute)
	heldJob(w, "held", &retry)
	w.at(lane.Building, "petebeegle")

	w.poll()

	if _, lines := outcomeLines(t, w.log.String()); !slices.Equal(lines, []outcomeLine{{"orthanc-7-held", "building", "usage_limit"}}) {
		t.Errorf("logged %+v, want one usage_limit", lines)
	}
}

func TestARetrosOutcomeIsLogged(t *testing.T) {
	w := newRetroWorld(t)
	w.log = &bytes.Buffer{}
	w.edit = func(e *engine.Engine) { e.Log = slog.New(slog.NewJSONHandler(w.log, nil)) }
	w.poll()
	w.runs.finish("run1", outcome(agentrun.Summary, planted, false))
	w.poll()
	w.poll()

	if _, lines := outcomeLines(t, w.log.String()); !slices.Equal(lines, []outcomeLine{{"orthanc-7-run1", "retro", "no_changes"}}) {
		t.Errorf("logged %+v, want one line for the retro", lines)
	}
}

// The dashboard's outcome query is tested against this same file, so the line
// and the query can't drift apart. This engine reports no metrics: the line
// doesn't depend on them.
func TestTheOutcomeLineIsTheOneTheDashboardReads(t *testing.T) {
	w := newWorld(t)
	w.jsonLog()
	w.at(lane.Building, "petebeegle")
	w.poll()
	w.runs.finish("run1", outcome(agentrun.Summary, "done", true))
	w.poll()

	raw, _ := outcomeLines(t, w.log.String())
	if len(raw) != 1 {
		t.Fatalf("%d outcome lines, want 1:\n%s", len(raw), w.log)
	}
	sample, err := os.ReadFile("../dashboard/testdata/controller.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	// All but the time, which comes first.
	_, got, _ := strings.Cut(raw[0], ",")
	_, want, _ := strings.Cut(string(sample), ",")
	if got != want {
		t.Errorf("the engine logs\n%swant, from the dashboard's sample,\n%s", got, want)
	}
}
