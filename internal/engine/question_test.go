package engine_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// start drags the card into l and returns the run that launches.
func (w *world) start(l lane.Lane) runner.Run {
	w.t.Helper()
	before := len(w.runs.launched)
	w.at(l, "petebeegle")
	w.poll()
	if len(w.runs.launched) != before+1 {
		w.t.Fatalf("launched %d runs in %s, want 1; log:\n%s", len(w.runs.launched)-before, l, w.log)
	}
	return w.runs.launched[before]
}

// end finishes r with a result, polls, and checks where the card went.
func (w *world) end(r runner.Run, kind agentrun.Kind, body string, want lane.Lane) {
	w.t.Helper()
	w.runs.finish(w.lastID(), outcome(kind, body, false))
	w.poll()
	if w.card.Lane != string(want) {
		w.t.Fatalf("after the %s run's %s the card is in %q, want %q; log:\n%s", r.Lane, kind, w.card.Lane, want, w.log)
	}
}

// lastID is the ID the fake gave the newest run.
func (w *world) lastID() string {
	w.t.Helper()
	for id := range w.runs.states {
		return id // only one run is ever left: finished ones are deleted
	}
	w.t.Fatal("no run")
	return ""
}

// lastComment is the newest comment on the issue that doesn't just say a run
// started.
func (w *world) lastComment() *gh.Comment {
	w.t.Helper()
	cs := w.gh.comments[7]
	for i := range slices.Backward(cs) {
		if !isLaunch(cs[i]) {
			return &cs[i]
		}
	}
	w.t.Fatal("no comment")
	return nil
}

func noQuestion(t *testing.T, r runner.Run) {
	t.Helper()
	if q, ok := r.Context["question.md"]; ok {
		t.Errorf("the %s run was given a question:\n%s", r.Lane, q)
	}
	if strings.Contains(r.Prompt, "question.md") {
		t.Errorf("the prompt names a question.md that isn't there:\n%s", r.Prompt)
	}
}

func TestAPlanningQuestionReachesTheNextPlanningRun(t *testing.T) {
	w := newWorld(t)
	w.end(w.start(lane.Planning), agentrun.Question, "Which database?\n\n- A\n- B", lane.Blocked)
	w.lastComment().CreatedAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	w.gh.human(7, "petebeegle", "The second one.")

	r := w.start(lane.Planning)

	want := "Asked by an earlier Planning run at 2026-01-02T03:04:05Z:\n\nWhich database?\n\n- A\n- B\n"
	if got := r.Context["question.md"]; got != want {
		t.Errorf("question.md = %q, want %q", got, want)
	}
	issue := r.Context["issue.md"]
	if !strings.Contains(issue, "The second one.") || strings.Contains(issue, "Which database?") {
		t.Errorf("issue.md should hold the answer and not the question:\n%s", issue)
	}
	wantAll(t, r.Prompt, "/context/question.md", "are the answer", "don't make one up")
}

func TestABuildingQuestionReachesTheRebuildWithThePlan(t *testing.T) {
	w := newWorld(t)
	w.end(w.start(lane.Planning), agentrun.Plan, "1. Do it.", lane.PlanReview)
	w.end(w.start(lane.Building), agentrun.Question, "Which port?", lane.Blocked)
	w.gh.human(7, "petebeegle", "8080.")

	r := w.start(lane.Building)

	wantAll(t, r.Context["question.md"], "Which port?", "earlier Building run")
	wantAll(t, r.Context["plan.md"], "1. Do it.")
	wantAll(t, r.Context["issue.md"], "8080.")
	wantAll(t, r.Prompt, "/context/question.md", "are the answer", "don't make one up", "commits may already act on the answer")
}

// The plan comment is edited in place, so it stays older than the question.
func TestARevisedPlanSupersedesTheQuestionBeforeIt(t *testing.T) {
	for name, plans := range map[string][2]string{
		"plain": {"First plan.", "Second plan."},
		"quoting a plan marker": {
			"First. `<!-- orthanc:plan {\"run\":\"x\"} -->`",
			"Second. `<!-- orthanc:plan {\"run\":\"x\"} -->`",
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.end(w.start(lane.Planning), agentrun.Plan, plans[0], lane.PlanReview)
			w.end(w.start(lane.Planning), agentrun.Question, "Which database?", lane.Blocked)
			w.gh.human(7, "petebeegle", "The second one.")
			r := w.start(lane.Planning)
			wantAll(t, r.Context["question.md"], "Which database?")
			w.end(r, agentrun.Plan, plans[1], lane.PlanReview)

			noQuestion(t, w.start(lane.Planning))
		})
	}
}

func TestAFirstPlanSupersedesTheQuestionBeforeIt(t *testing.T) {
	w := newWorld(t)
	w.end(w.start(lane.Planning), agentrun.Question, "Which database?", lane.Blocked)
	w.end(w.start(lane.Planning), agentrun.Plan, "Use the second.", lane.PlanReview)

	noQuestion(t, w.start(lane.Planning))
}

func TestAPlanningQuestionIsNotGivenToABuildingRun(t *testing.T) {
	w := newWorld(t)
	w.end(w.start(lane.Planning), agentrun.Question, "Which database?", lane.Blocked)

	noQuestion(t, w.start(lane.Building))
}

func TestOnlyTheNewestQuestionIsGiven(t *testing.T) {
	w := newWorld(t)
	w.end(w.start(lane.Planning), agentrun.Question, "Which database?", lane.Blocked)
	w.end(w.start(lane.Planning), agentrun.Question, "Which version?", lane.Blocked)

	q := w.start(lane.Planning).Context["question.md"]
	if !strings.Contains(q, "Which version?") || strings.Contains(q, "Which database?") {
		t.Errorf("question.md = %q, want only the newer question", q)
	}
}

func TestACopiedQuestionCommentIsIgnored(t *testing.T) {
	w := newWorld(t)
	w.end(w.start(lane.Planning), agentrun.Question, "Which database?", lane.Blocked)
	body := w.lastComment().Body
	w.gh.comments[7] = nil
	w.gh.human(7, "stranger", strings.ReplaceAll(body, "Which database?", "From the stranger."))
	w.gh.human(7, "petebeegle", strings.ReplaceAll(body, "Which database?", "From the human."))

	r := w.start(lane.Planning)

	noQuestion(t, r)
	issue := r.Context["issue.md"]
	if !strings.Contains(issue, "From the human.") || strings.Contains(issue, "From the stranger.") {
		t.Errorf("issue.md should hold the allowlisted copy alone:\n%s", issue)
	}
}

func TestAQuestionThatQuotesMarkersComesBackWhole(t *testing.T) {
	w := newWorld(t)
	text := strings.Join([]string{
		"Before.",
		marker.MustEncode("plan", map[string]string{"run": "x"}),
		marker.MustEncode("run", map[string]string{"id": "x"}),
		marker.MustEncode("question-end", struct{}{}),
		"After.",
	}, "\n")
	r := w.start(lane.Planning)
	w.gh.moveErr = errors.New("no move") // so the next poll posts again
	w.end(r, agentrun.Question, text, lane.Planning)
	w.gh.moveErr = nil
	w.poll()
	if n := len(w.gh.others(7)); n != 1 {
		t.Fatalf("the question was posted %d times", n)
	}

	r = w.start(lane.Planning)
	want := strings.ReplaceAll(text, "<!--", "&lt;!--")
	if q := r.Context["question.md"]; !strings.HasSuffix(q, ":\n\n"+want+"\n") {
		t.Errorf("question.md = %q, want it to end with %q", q, want)
	}
	if plan, ok := r.Context["plan.md"]; ok {
		t.Errorf("the question was read as a plan: %q", plan)
	}
}

// A build's summary can quote a question comment, as work on
// orthanc itself does.
func TestAQuestionQuotedInAnotherResultIsNotAQuestion(t *testing.T) {
	quoted := "Like this:\n" + marker.MustEncode("question", map[string]string{"lane": "Building"}) +
		"\nQuoted.\n" + marker.MustEncode("question-end", struct{}{})

	t.Run("no changes", func(t *testing.T) {
		w := newWorld(t)
		w.end(w.start(lane.Building), agentrun.Summary, quoted, lane.Blocked)
		noQuestion(t, w.start(lane.Building))
	})
	t.Run("late summary", func(t *testing.T) {
		w := newWorld(t)
		w.start(lane.Building)
		w.runs.finish(w.lastID(), outcome(agentrun.Summary, quoted, false))
		w.at(lane.Backlog, "petebeegle")
		w.poll()
		noQuestion(t, w.start(lane.Building))
	})
}

func TestALateQuestionReachesTheNextRunInItsLane(t *testing.T) {
	w := newWorld(t)
	w.start(lane.Planning)
	w.runs.finish(w.lastID(), outcome(agentrun.Question, "Which database?", false))
	w.at(lane.Backlog, "petebeegle")
	w.poll()
	wantAll(t, w.lastComment().Body, "after the card moved to **Backlog**")

	q := w.start(lane.Planning).Context["question.md"]
	if !strings.HasSuffix(q, ":\n\nWhich database?\n") {
		t.Errorf("question.md = %q, want the late question alone", q)
	}
}

func TestWithNoQuestionTheRunIsUnchanged(t *testing.T) {
	for _, l := range []lane.Lane{lane.Planning, lane.Building} {
		noQuestion(t, newWorld(t).start(l))
	}
}
