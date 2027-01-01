package engine_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/engine"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/metrics"
	"github.com/petebeegle-lab/orthanc/internal/runner"
	"github.com/petebeegle-lab/orthanc/internal/tier"
)

type finishedRun struct {
	Lane    lane.Lane
	Outcome string
	Model   string
	Tier    tier.Tier
	D       time.Duration
	Usage   *agentrun.Usage
}

type queuedRun struct {
	Lane lane.Lane
	Wait time.Duration
}

type configValid struct {
	repo  string
	valid bool
}

type fakeMetrics struct {
	finished []finishedRun
	queued   []queuedRun
	valid    []configValid
	active   [][]metrics.ActiveRun // one report per poll
	cards    []metrics.Card
	expected []string // the models and tiers passed to ExpectCards
}

func (m *fakeMetrics) CardFinished(c metrics.Card) { m.cards = append(m.cards, c) }

func (m *fakeMetrics) ExpectCards(model, buildTier string) {
	m.expected = append(m.expected, model+" "+buildTier)
}

func (m *fakeMetrics) ActiveRuns(runs []metrics.ActiveRun) { m.active = append(m.active, runs) }

func (m *fakeMetrics) RunFinished(l lane.Lane, outcome, model string, bt tier.Tier, d time.Duration, u *agentrun.Usage) {
	if !slices.Contains(engine.Outcomes, outcome) {
		panic("outcome " + outcome + " isn't in engine.Outcomes")
	}
	m.finished = append(m.finished, finishedRun{l, outcome, model, bt, d, u})
}

func (m *fakeMetrics) RepoConfigValid(repo string, valid bool) {
	m.valid = append(m.valid, configValid{repo, valid})
}

func (m *fakeMetrics) Queued(l lane.Lane, wait time.Duration) {
	m.queued = append(m.queued, queuedRun{l, wait})
}

// metricsWorld is a world whose engine reports to a fakeMetrics at a fixed clock.
func metricsWorld(t *testing.T) (*world, *fakeMetrics) {
	w := newWorld(t)
	m := &fakeMetrics{}
	w.eng.Metrics = m
	w.eng.Now = func() time.Time { return t0.Add(time.Hour) }
	return w, m
}

// timed gives run id a start and, if done, an end.
func (f *fakeRuns) timed(id, model string, start, end time.Time) {
	f.states[id].Model, f.states[id].Started, f.states[id].Finished = model, start, end
}

func TestAPlanRunIsRecordedOnceItIsRetired(t *testing.T) {
	w, m := metricsWorld(t)
	w.at(lane.Ready, "petebeegle")
	w.poll()
	usage := &agentrun.Usage{InputTokens: 5, OutputTokens: 6, CostUSD: 0.2}
	o := outcome(agentrun.Plan, "1. Do it.", false)
	o.Usage = usage
	w.runs.finish("run1", o)
	w.runs.timed("run1", "claude-opus-5-5", t0, t0.Add(7*time.Minute))
	if len(m.finished) != 0 {
		t.Fatalf("recorded a run that was still going: %+v", m.finished)
	}

	w.poll()
	w.poll()

	want := finishedRun{lane.Planning, "plan", "claude-opus-5-5", "", 7 * time.Minute, usage}
	if len(m.finished) != 1 || m.finished[0] != want {
		t.Errorf("finished = %+v, want exactly %+v", m.finished, want)
	}
}

func TestAFailedRetireRecordsNothingAndTheNextPollRecordsOnce(t *testing.T) {
	w, m := metricsWorld(t)
	w.at(lane.Ready, "petebeegle")
	w.poll()
	w.runs.finish("run1", outcome(agentrun.Plan, "1. Do it.", false))
	w.runs.timed("run1", "m", t0, t0.Add(time.Minute))

	w.runs.retireErr = errors.New("api down")
	w.poll()
	if len(m.finished) != 0 {
		t.Fatalf("recorded %+v although the run was not retired", m.finished)
	}
	w.runs.retireErr = nil
	w.poll()
	w.poll()
	if len(m.finished) != 1 {
		t.Errorf("finished = %+v, want one", m.finished)
	}
}

func TestAJobThatIsAlreadyGoneIsNotRecorded(t *testing.T) {
	w, m := metricsWorld(t)
	w.at(lane.Ready, "petebeegle")
	w.poll()
	w.runs.finish("run1", outcome(agentrun.Plan, "1. Do it.", false))
	w.runs.retireErr = runner.ErrNoRun
	w.poll()
	if len(m.finished) != 0 {
		t.Errorf("finished = %+v", m.finished)
	}
}

func TestACancelledRunIsRecordedAsCancelledAndEndsNow(t *testing.T) {
	w, m := metricsWorld(t)
	w.at(lane.Building, "petebeegle")
	w.poll()
	w.runs.timed("run1", "claude-sonnet-5-5", t0.Add(50*time.Minute), time.Time{})
	w.at(lane.Blocked, "petebeegle")

	w.poll()

	want := finishedRun{lane.Building, "cancelled", "claude-sonnet-5-5", "normal", 10 * time.Minute, nil}
	if len(m.finished) != 1 || m.finished[0] != want {
		t.Errorf("finished = %+v, want %+v", m.finished, want)
	}
}

func TestEachKindOfEndHasItsOutcomeLabel(t *testing.T) {
	cases := map[string]struct {
		lane    lane.Lane
		setup   func(w *world)
		outcome string
	}{
		"summary":                        {lane.Building, func(w *world) { w.runs.finish("run1", outcome(agentrun.Summary, "done", true)) }, "summary"},
		"refinement":                     {lane.Refining, func(w *world) { w.runs.finish("run1", outcome(agentrun.Refinement, "proposal", false)) }, "refinement"},
		"no changes":                     {lane.Building, func(w *world) { w.runs.finish("run1", outcome(agentrun.Summary, "nothing", false)) }, "no_changes"},
		"question":                       {lane.Building, func(w *world) { w.runs.finish("run1", outcome(agentrun.Question, "which?", false)) }, "question"},
		"timeout":                        {lane.Building, func(w *world) { w.runs.timeOut("run1") }, "timed_out"},
		"stopped at the limit":           {lane.Building, func(w *world) { w.runs.stopAtLimit("run1", agentrun.Outcome{Pushed: true}) }, "timed_out"},
		"error that mentions a deadline": {lane.Building, func(w *world) { w.runs.fail("run1", "push: DeadlineExceeded") }, "failed"},
		"error":                          {lane.Building, func(w *world) { w.runs.fail("run1", "pod crashed") }, "failed"},
		"no outcome":                     {lane.Building, func(w *world) { w.runs.states["run1"].Phase = runner.Succeeded }, "failed"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			w, m := metricsWorld(t)
			w.at(tc.lane, "petebeegle")
			w.poll()
			tc.setup(w)
			w.poll()
			if len(m.finished) != 1 || m.finished[0].Outcome != tc.outcome {
				t.Errorf("finished = %+v, want one %q", m.finished, tc.outcome)
			}
		})
	}
}

func TestARetryRecordsTheFailureAndItsRelaunchRecordsNoQueueTime(t *testing.T) {
	w, m := metricsWorld(t)
	w.at(lane.Building, "petebeegle")
	w.poll()
	if len(m.queued) != 1 {
		t.Fatalf("the first launch recorded queue time %+v, want one", m.queued)
	}
	w.runs.fail("run1", "pod crashed")
	w.poll()

	if len(m.finished) != 1 || m.finished[0].Outcome != "failed" {
		t.Errorf("finished = %+v, want one failed", m.finished)
	}
	if len(m.queued) != 1 {
		t.Errorf("the retry recorded queue time: %+v", m.queued)
	}
	if len(w.runs.launched) != 2 {
		t.Fatalf("launched %d", len(w.runs.launched))
	}
}

func TestAHeldRunRecordsUsageLimitAndItsRelaunchNoQueueTime(t *testing.T) {
	w := newWorld(t)
	m := &fakeMetrics{}
	retry := t0.Add(10 * time.Minute)
	heldJob(w, "held", &retry)
	w.runs.states["held"].Model = "claude-sonnet-5-5"
	w.runs.states["held"].Outcome.Usage = &agentrun.Usage{InputTokens: 3}
	e := w.engine(2)
	e.Metrics = m
	e.Now = func() time.Time { return retry }

	w.observe(e, [3]int{7, laneIndex(t, lane.Building), 0})

	if len(m.finished) != 1 || m.finished[0].Outcome != "usage_limit" || m.finished[0].Usage == nil || m.finished[0].Usage.InputTokens != 3 {
		t.Errorf("finished = %+v", m.finished)
	}
	if len(w.runs.launched) != 1 || len(m.queued) != 0 {
		t.Errorf("launched %d, queued %+v; a relaunch waited for nothing", len(w.runs.launched), m.queued)
	}
}

func TestAQueuedCardRecordsHowLongItWaitedForASlot(t *testing.T) {
	w := newWorld(t)
	m := &fakeMetrics{}
	w.runs.occupy("a", runner.Running)
	w.runs.occupy("b", runner.Running)
	e := w.engine(2)
	e.Metrics = m
	b := laneIndex(t, lane.Building)

	w.observe(e, [3]int{7, b, 0})
	if len(m.queued) != 0 {
		t.Fatalf("recorded queue time for a card that did not start: %+v", m.queued)
	}
	delete(w.runs.states, "a")
	e.Now = func() time.Time { return t0.Add(25 * time.Minute) }
	w.observe(e, [3]int{7, b, 0})

	if len(m.queued) != 1 || m.queued[0] != (queuedRun{lane.Building, 25 * time.Minute}) {
		t.Errorf("queued = %+v, want 25m in Building", m.queued)
	}
}

func TestEveryPostLinksToTheRunsLogs(t *testing.T) {
	const link = "https://grafana.example.com/explore?job={job}"
	type scenario struct {
		name  string
		setup func(w *world)
		check func(w *world) string // the text that must hold the link
	}
	lastComment := func(w *world) string {
		cs := w.gh.others(7)
		return cs[len(cs)-1].Body
	}
	building := func(w *world) { w.at(lane.Building, "petebeegle"); w.poll() }
	scenarios := []scenario{
		{"plan", func(w *world) {
			w.at(lane.Planning, "petebeegle")
			w.poll()
			w.runs.finish("run1", outcome(agentrun.Plan, "1. Do.", false))
			w.poll()
		}, lastComment},
		{"question", func(w *world) {
			building(w)
			w.runs.finish("run1", outcome(agentrun.Question, "which?", false))
			w.poll()
		}, lastComment},
		{"no changes", func(w *world) {
			building(w)
			w.runs.finish("run1", outcome(agentrun.Summary, "nothing", false))
			w.poll()
		}, lastComment},
		{"retry", func(w *world) { building(w); w.runs.fail("run1", "boom"); w.poll() }, lastComment},
		{"failure", func(w *world) {
			building(w)
			w.runs.fail("run1", "boom")
			w.poll()
			w.runs.fail("run2", "boom")
			w.poll()
		}, lastComment},
		{"late", func(w *world) {
			building(w)
			w.at(lane.Blocked, "petebeegle")
			w.runs.finish("run1", outcome(agentrun.Summary, "done", true))
			w.poll()
		}, lastComment},
		{"held", func(w *world) {
			heldJob(w, "held", nil)
			w.at(lane.Building, "petebeegle")
			w.poll()
		}, lastComment},
		{"cancelled", func(w *world) { building(w); w.at(lane.Blocked, "petebeegle"); w.poll() }, lastComment},
		{"new PR body", func(w *world) {
			building(w)
			w.runs.finish("run1", outcome(agentrun.Summary, "done", true))
			w.poll()
		}, func(w *world) string { return w.gh.created[0].Body }},
		{"pushed new commits", func(w *world) {
			building(w)
			w.gh.prs["orthanc/7-add-the-thing"] = &gh.PR{Number: 41, State: "open"}
			w.runs.finish("run1", outcome(agentrun.Summary, "more", true))
			w.poll()
		}, func(w *world) string {
			cs := w.gh.comments[41]
			return cs[len(cs)-1].Body
		}},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			w := newWorld(t)
			w.eng.LogsURL = link
			sc.setup(w)
			text := sc.check(w)
			if !strings.Contains(text, "[Logs](https://grafana.example.com/explore?job=orthanc-7-") {
				t.Errorf("no filled logs link in:\n%s", text)
			}
		})
	}
}

func TestEveryPostNamesTheJobWithoutALogsURL(t *testing.T) {
	w := newWorld(t)
	w.eng.Namespace = "orthanc"
	w.at(lane.Building, "petebeegle")
	w.poll()
	w.runs.finish("run1", outcome(agentrun.Question, "which?", false))
	w.poll()
	cs := w.gh.comments[7]
	if body := cs[len(cs)-1].Body; !strings.Contains(body, "Job `orthanc-7-run1` in namespace `orthanc`") {
		t.Errorf("comment = %s", body)
	}
}

func TestThePlanLinksToItsLogsButAgentsNeverSeeTheLink(t *testing.T) {
	w := newWorld(t)
	w.eng.LogsURL = "https://grafana.example.com/explore?job={job}"
	w.at(lane.Planning, "petebeegle")
	w.poll()
	w.runs.finish("run1", outcome(agentrun.Plan, "1. Do it.", false))
	w.poll()
	if body := w.gh.bodies(7); !strings.Contains(body, "[Logs](") {
		t.Fatalf("the plan comment has no link:\n%s", body)
	}

	w.at(lane.Building, "petebeegle")
	w.poll()
	plan := w.runs.launched[1].Context["plan.md"]
	if plan != "1. Do it." {
		t.Errorf("plan.md = %q, want the plan alone", plan)
	}
}
