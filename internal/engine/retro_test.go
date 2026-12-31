package engine_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/controller"
	"github.com/petebeegle-lab/orthanc/internal/engine"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/labcontext"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/repoconfig"
	"github.com/petebeegle-lab/orthanc/internal/runner"
	"github.com/petebeegle-lab/orthanc/internal/trust"
)

const (
	contextRepo = "petebeegle-lab/context"
	planted     = "PLANTED-TEXT"
)

// retroWorld is a board whose card 7 is in Done with a merged pull request and
// the transcripts of two runs. Every poll uses a new Engine, as after a restart.
type retroWorld struct {
	*world
	saved *fakeTranscripts
	lab   *fakeLab
	cards []gh.Card
	limit int
	now   time.Time
	edit  func(*engine.Engine)
	// one keeps one Engine for every poll once it is set, as with no restart.
	one    bool
	engine *engine.Engine
	// project is the board that is polled.
	project int
}

func newRetroWorld(t *testing.T) *retroWorld {
	t.Helper()
	w := &retroWorld{world: newWorld(t), limit: 2, now: t0.Add(24 * time.Hour), project: 1}
	w.saved = &fakeTranscripts{runs: w.runs}
	w.lab = &fakeLab{loaded: labcontext.Loaded{SHA: "c1", Files: []labcontext.File{
		{Path: "lab/AGENTS.md", Data: []byte(secretText)},
		{Path: "skills/retro/SKILL.md", Data: []byte("r"), Skill: true},
		{Path: "skills/writing-for-agents/SKILL.md", Data: []byte("w"), Skill: true},
	}}}
	w.gh.lists = map[string][]gh.PR{}
	w.gh.listErr = map[string]error{}
	w.done(7, 0)
	return w
}

// put adds a card that the human moved to l, minutes after t0.
func (w *retroWorld) put(n int, l lane.Lane, minutes int) *gh.Card {
	w.cards = append(w.cards, gh.Card{
		ItemID: fmt.Sprintf("I%d", n), Lane: string(l),
		Issue:    gh.Issue{Repo: repo, Number: n, Title: "Add the thing", Body: "Please add the thing.", Author: account("petebeegle"), State: "OPEN"},
		LastMove: &gh.Move{Actor: account("petebeegle"), To: string(l), At: t0.Add(time.Duration(minutes) * time.Minute)},
	})
	return &w.cards[len(w.cards)-1]
}

func branchOf(n int) string { return fmt.Sprintf("orthanc/%d-add-the-thing", n) }

// done adds a closed card in Done with a merged pull request and transcripts.
func (w *retroWorld) done(n, minutes int) {
	w.put(n, lane.Done, minutes).Issue.State = "CLOSED"
	w.gh.lists[branchOf(n)] = []gh.PR{{Number: 1000 + n, State: "closed", Merged: true, URL: fmt.Sprintf("https://example/pull/%d", 1000+n)}}
	for i, l := range []lane.Lane{lane.Building, lane.Planning} { // out of order
		tr := transcript(repo, n, fmt.Sprintf("old%d-%d", n, 2-i))
		tr.Lane, tr.Branch, tr.Started = l, branchOf(n), t0.Add(-time.Duration(i+1)*time.Hour)
		w.saved.kept = append(w.saved.kept, tr)
	}
}

func (w *retroWorld) poll() {
	w.t.Helper()
	e := &engine.Engine{
		GitHub: w.gh, Runs: w.runs, Trust: trust.New([]string{"petebeegle"}), Self: self, Limit: w.limit,
		Log: slog.New(slog.NewTextHandler(w.log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now: func() time.Time { return w.now }, Lab: w.lab, Transcripts: w.saved, RetroRepo: contextRepo,
	}
	if w.edit != nil {
		w.edit(e)
	}
	if w.one {
		if w.engine == nil {
			w.engine = e
		}
		e = w.engine
	}
	w.board.Cards = w.cards
	var views []controller.View
	for _, c := range w.cards {
		views = append(views, controller.View{Card: c})
	}
	e.Observe(context.Background(), config.Board{Owner: "petebeegle-lab", Project: w.project, Repos: []string{"orthanc"}}, w.board, views)
}

// retros returns the launched retros' issues.
func (w *retroWorld) retros() []int {
	var out []int
	for _, r := range w.runs.launched {
		if r.Lane == lane.Retro {
			out = append(out, r.Issue)
		}
	}
	return out
}

func (w *retroWorld) wantRetros(issues ...int) {
	w.t.Helper()
	if got := w.retros(); !slices.Equal(got, issues) {
		w.t.Fatalf("retros launched for %v, want %v; log:\n%s", got, issues, w.log)
	}
}

func (w *retroWorld) comment(n int) string {
	w.t.Helper()
	if len(w.gh.comments[n]) != 1 {
		w.t.Fatalf("%d comments on #%d, want 1: %s", len(w.gh.comments[n]), n, w.gh.bodies(n))
	}
	return w.gh.comments[n][0].Body
}

func TestAMergedDoneCardGetsOneRetro(t *testing.T) {
	w := newRetroWorld(t)
	w.poll()
	w.wantRetros(7)
	w.poll()
	w.runs.finish("run1", outcome(agentrun.Summary, "What later runs should know.", true))
	for range 3 {
		w.poll()
	}
	w.wantRetros(7)
	if len(w.gh.created) != 1 || w.gh.createdIn[0] != contextRepo {
		t.Fatalf("created %+v in %v, want one pull request in the context repo", w.gh.created, w.gh.createdIn)
	}
	pr := w.gh.created[0]
	if pr.Head != "orthanc/retro-orthanc-7" || pr.Base != "main" || !strings.Contains(pr.Body, "What later runs should know.") || !strings.Contains(pr.Title, "orthanc#7") {
		t.Errorf("pull request = %+v", pr)
	}
	if c := w.comment(7); !strings.HasPrefix(c, "Retro: https://example/pull\n") || strings.Contains(c, "later runs") {
		t.Errorf("comment = %q", c)
	}
	if len(w.gh.moves) != 0 || len(w.runs.states) != 0 || len(w.saved.kept) != 0 || len(w.saved.attempts) != 0 {
		t.Errorf("moves %v, Jobs %v, transcripts %s, saves %v; want none", w.gh.moves, w.runs.states, w.saved.names(), w.saved.attempts)
	}
}

// Every write of a retro's life fails in turn, before or after it took effect,
// with a new Engine at each poll.
func TestARetroSurvivesAFailureAtEveryWrite(t *testing.T) {
	// The clean run's writes: launch, PR, comment, retire the run, delete two transcripts.
	const writes = 6
	for at := 0; at <= writes; at++ {
		for _, after := range []bool{false, true} {
			t.Run(fmt.Sprintf("write %d, took effect %v", at, after), func(t *testing.T) {
				w := newRetroWorld(t)
				f := &faults{at: at, after: after}
				w.gh.faults, w.runs.faults = f, f
				for range 8 {
					w.poll()
					for id, st := range w.runs.states {
						if st.Phase == runner.Running {
							w.runs.finish(id, outcome(agentrun.Summary, "Learned.", true))
						}
					}
				}
				if at == 0 && f.writes != writes {
					t.Fatalf("a clean retro makes %d writes, but this test covers %d", f.writes, writes)
				}
				w.wantRetros(7)
				if len(w.gh.created) != 1 || countMarkers(w.gh, 7, "retro") != 1 || len(w.gh.comments[7]) != 1 {
					t.Errorf("%d pull requests, comments:\n%s", len(w.gh.created), w.gh.bodies(7))
				}
				if len(w.runs.states) != 0 || len(w.saved.kept) != 0 || len(w.gh.moves) != 0 {
					t.Errorf("Jobs %v, transcripts %q, moves %v; want none left", w.runs.states, w.saved.names(), w.gh.moves)
				}
			})
		}
	}
}

func TestWhenNoRetroStarts(t *testing.T) {
	merged := func(n int) gh.PR { return gh.PR{Number: n, State: "closed", Merged: true} }
	mark := func(w *retroWorld, author, body string) { w.gh.human(7, author, body) }
	retroMark := marker.MustEncode("retro", map[string]string{"run": "x"})
	for name, tc := range map[string]struct {
		set    func(w *retroWorld)
		starts bool
		kept   int // transcripts left
	}{
		"as it is":                {func(*retroWorld) {}, true, 2},
		"the value is off":        {func(w *retroWorld) { w.edit = func(e *engine.Engine) { e.Transcripts = nil } }, false, 2},
		"no context repo":         {func(w *retroWorld) { w.edit = func(e *engine.Engine) { e.RetroRepo = "" } }, false, 2},
		"the list failed":         {func(w *retroWorld) { w.saved.listErr = errors.New("api down") }, false, 2},
		"no transcripts":          {func(w *retroWorld) { w.saved.kept = nil }, false, 0},
		"not in Done":             {func(w *retroWorld) { w.cards[0].Lane, w.cards[0].Issue.State = string(lane.PRReview), "OPEN" }, false, 2},
		"closed without a merge":  {func(w *retroWorld) { w.gh.lists[branchOf(7)] = []gh.PR{{Number: 1, State: "closed"}} }, false, 2},
		"no pull request":         {func(w *retroWorld) { w.gh.lists = nil }, false, 2},
		"still open":              {func(w *retroWorld) { w.gh.lists[branchOf(7)] = []gh.PR{{Number: 1, State: "open"}} }, false, 2},
		"already done":            {func(w *retroWorld) { mark(w, self, "Retro.\n\n"+retroMark) }, false, 0},
		"a stranger's marker":     {func(w *retroWorld) { mark(w, "stranger", retroMark) }, true, 2},
		"a namesake's marker":     {func(w *retroWorld) { mark(w, namesake, retroMark) }, true, 2},
		"the person's own marker": {func(w *retroWorld) { mark(w, "petebeegle", retroMark) }, true, 2},
		"a plan that quotes a marker": {func(w *retroWorld) {
			mark(w, self, "Plan: "+retroMark+"\n\n"+marker.MustEncode("plan", map[string]string{"run": "p"}))
		}, true, 2},
		"no retro skill":              {func(w *retroWorld) { w.lab.loaded.Files = w.lab.loaded.Files[2:] }, false, 2},
		"no writing-for-agents skill": {func(w *retroWorld) { w.lab.loaded.Files = w.lab.loaded.Files[:2] }, false, 2},
		"the lab can't be read":       {func(w *retroWorld) { w.lab.err = errors.New("over budget") }, false, 2},
		"a run on hold": {func(w *retroWorld) {
			w.runs.occupy("held", runner.Failed)
			at := w.now.Add(time.Hour)
			w.runs.states["held"].RetryAt = &at
		}, false, 2},
		"no free slot":         {func(w *retroWorld) { w.limit = 1; w.runs.occupy("busy", runner.Running) }, false, 2},
		"renamed between runs": {func(w *retroWorld) { w.cards[0].Issue.Title = "Another name" }, true, 2},
		"merged under the new name": {func(w *retroWorld) {
			w.cards[0].Issue.Title = "New"
			w.gh.lists = map[string][]gh.PR{"orthanc/7-new": {merged(3)}}
		}, true, 2},
		"a newer closed one on branch": {func(w *retroWorld) { w.gh.lists[branchOf(7)] = []gh.PR{{Number: 5, State: "closed"}, merged(3)} }, true, 2},
		"a newer open one on branch":   {func(w *retroWorld) { w.gh.lists[branchOf(7)] = []gh.PR{{Number: 5, State: "open"}, merged(3)} }, true, 2},
		"an invalid repo config":       {func(w *retroWorld) { w.edit = func(e *engine.Engine) { e.Repos = badConfig{} } }, true, 2},
	} {
		t.Run(name, func(t *testing.T) {
			w := newRetroWorld(t)
			tc.set(w)
			w.poll()
			if got := len(w.retros()) == 1; got != tc.starts || len(w.saved.kept) != tc.kept {
				t.Errorf("started = %v, %d transcripts kept; want %v, %d; log:\n%s", got, len(w.saved.kept), tc.starts, tc.kept, w.log)
			}
			if len(w.gh.moves) != 0 {
				t.Errorf("moves = %v", w.gh.moves)
			}
		})
	}
}

type badConfig struct{}

func (badConfig) Load(context.Context, string) (repoconfig.Loaded, error) {
	return repoconfig.Loaded{SHA: "s", Err: errors.New("bad"), Settings: repoconfig.Settings{AgentImage: "repo/image"}}, nil
}

func TestAMissingSkillIsLoggedOnce(t *testing.T) {
	w := newRetroWorld(t)
	w.lab.loaded.Files = nil
	var e *engine.Engine
	w.edit = func(fresh *engine.Engine) { // one controller this time
		if e == nil {
			e = &engine.Engine{GitHub: fresh.GitHub, Runs: fresh.Runs, Trust: fresh.Trust, Self: self, Log: fresh.Log, Lab: fresh.Lab, Transcripts: fresh.Transcripts, RetroRepo: contextRepo}
		}
		w.runs.states = map[string]*runner.State{}
	}
	w.poll()
	var views []controller.View
	for _, c := range w.cards {
		views = append(views, controller.View{Card: c})
	}
	w.log.Reset()
	for range 3 {
		e.Observe(context.Background(), config.Board{Owner: "petebeegle-lab", Project: 1, Repos: []string{"orthanc"}}, w.board, views)
	}
	if n := strings.Count(w.log.String(), "skills/retro/SKILL.md"); n != 1 {
		t.Errorf("logged %d times, want once:\n%s", n, w.log)
	}
}

func TestAPullRequestOpenFor31DaysStillGetsItsRetro(t *testing.T) {
	w := newRetroWorld(t)
	merged := w.gh.lists[branchOf(7)]
	w.gh.lists[branchOf(7)] = []gh.PR{{Number: 1007, State: "open"}}
	for range 31 {
		w.poll()
		w.now = w.now.Add(24 * time.Hour)
	}
	w.wantRetros()
	w.gh.lists[branchOf(7)] = merged
	w.poll()
	w.wantRetros(7)
}

func TestWaitingCardsGoAheadOfRetros(t *testing.T) {
	t.Run("the last slot", func(t *testing.T) {
		w := newRetroWorld(t)
		w.limit = 1
		w.put(8, lane.Building, 60)
		w.poll()
		if got := launchedIssues(w.world); !slices.Equal(got, []int{8}) {
			t.Fatalf("launched %v, want the card first", got)
		}
	})
	t.Run("a launch that failed", func(t *testing.T) {
		w := newRetroWorld(t)
		w.put(8, lane.Building, 60)
		w.runs.faults = &faults{at: 1}
		w.poll()
		w.wantRetros()
		w.poll()
		w.wantRetros(7)
	})
	t.Run("a card that couldn't be read", func(t *testing.T) {
		w := newRetroWorld(t)
		w.put(8, lane.Building, 60)
		w.runs.states["b"] = &runner.State{ID: "b", Repo: repo, Issue: 8, Lane: lane.Building, Phase: runner.Failed}
		w.edit = func(e *engine.Engine) { e.Runs = brokenGet{w.runs} }
		w.poll()
		w.wantRetros()
	})
	t.Run("a card that just hit the usage limit", func(t *testing.T) {
		w := newRetroWorld(t)
		w.put(8, lane.Building, 60)
		w.runs.states["b"] = &runner.State{ID: "b", Repo: repo, Issue: 8, Lane: lane.Building, Phase: runner.Succeeded, Outcome: &agentrun.Outcome{UsageLimit: true}}
		w.poll()
		w.wantRetros()
	})
}

type brokenGet struct{ *fakeRuns }

func (brokenGet) Get(context.Context, string) (runner.State, error) {
	return runner.State{}, errors.New("api down")
}

func TestOneRetroAtATimeOldestFirst(t *testing.T) {
	w := newRetroWorld(t)
	w.limit = 5
	w.done(6, 30)
	w.done(9, -30)
	w.poll()
	w.wantRetros(9)
	w.poll() // running
	w.wantRetros(9)
	w.runs.finish("run1", outcome(agentrun.Summary, "x", true))
	w.gh.prErr = errors.New("no access") // finished, and can't be handled
	w.poll()
	w.wantRetros(9)
	w.gh.prErr = nil
	w.poll()
	w.wantRetros(9, 7)
	w.runs.finish("run2", &agentrun.Outcome{UsageLimit: true})
	w.poll() // put on hold
	w.poll() // held
	w.wantRetros(9, 7)
}

func TestARetroLeavesCardsAlone(t *testing.T) {
	// A card dragged back out of Done runs as ever beside its retro.
	w := newRetroWorld(t)
	w.poll()
	w.cards[0].Lane, w.cards[0].Issue.State = string(lane.Building), "OPEN"
	w.poll()
	if got := launchedIssues(w.world); !slices.Equal(got, []int{7, 7}) || w.runs.launched[1].Lane != lane.Building || len(w.runs.deleted) != 0 {
		t.Errorf("launched %v, deleted %v; want the build beside the retro", got, w.runs.deleted)
	}
}

func TestASuspendedRetroIsClearedAndRelaunched(t *testing.T) {
	suspended := func(w *retroWorld) {
		w.runs.states["half"] = &runner.State{ID: "half", Repo: repo, Issue: 7, Lane: lane.Retro, Phase: runner.Pending}
	}
	t.Run("cleared", func(t *testing.T) {
		w := newRetroWorld(t)
		w.limit = 1
		suspended(w)
		w.poll()
		w.wantRetros(7)
		if !slices.Equal(w.runs.deleted, []string{"half"}) || len(w.gh.comments[7]) != 0 {
			t.Errorf("deleted %v, comments %q", w.runs.deleted, w.gh.bodies(7))
		}
	})
	t.Run("the delete fails", func(t *testing.T) {
		w := newRetroWorld(t)
		w.limit = 1
		suspended(w)
		w.put(8, lane.Building, 60)
		w.runs.cancelErr = errors.New("api down")
		w.poll()
		if len(w.runs.launched) != 0 {
			t.Errorf("launched %v though the suspended Job holds the only slot", launchedIssues(w.world))
		}
	})
	t.Run("the value is off", func(t *testing.T) {
		w := newRetroWorld(t)
		suspended(w)
		w.edit = func(e *engine.Engine) { e.Transcripts, e.RetroRepo = nil, "" }
		w.poll()
		w.wantRetros()
		if len(w.runs.states) != 0 {
			t.Errorf("the suspended Job is still there")
		}
	})
}

func TestHowARetroEnds(t *testing.T) {
	timedOut := &agentrun.Outcome{TimedOut: true, Pushed: true}
	for name, tc := range map[string]struct {
		end  func(w *retroWorld)
		says string
		prs  int
	}{
		"with findings":     {func(w *retroWorld) { w.runs.finish("run1", outcome(agentrun.Summary, planted, true)) }, "Retro: https://example/pull\n", 1},
		"nothing to record": {func(w *retroWorld) { w.runs.finish("run1", outcome(agentrun.Summary, planted, false)) }, "The retro found nothing to record.\n", 0},
		"a question":        {func(w *retroWorld) { w.runs.finish("run1", outcome(agentrun.Question, planted, true)) }, "The retro failed.", 0},
		"a crash":           {func(w *retroWorld) { w.runs.fail("run1", planted) }, "The retro failed.", 0},
		"a refused push": {func(w *retroWorld) {
			o := outcome(agentrun.Summary, planted, false)
			o.Error = "refusing to push: " + planted
			w.runs.finish("run1", o)
			w.runs.fail("run1", o.Error)
		}, "The retro failed.", 0},
		"a timeout": {func(w *retroWorld) { w.runs.finish("run1", timedOut); w.runs.timeOut("run1") }, "The retro timed out after 45m.", 0},
		"a timeout, value off": {func(w *retroWorld) {
			w.runs.timeOut("run1")
			w.edit = func(e *engine.Engine) { e.Transcripts, e.RetroRepo = nil, "" }
		}, "The retro timed out after 45m.", 0},
		"findings, value off": {func(w *retroWorld) {
			w.runs.finish("run1", outcome(agentrun.Summary, planted, true))
			w.edit = func(e *engine.Engine) { e.Transcripts, e.RetroRepo = nil, "" }
		}, "Retro: https://example/pull\n", 1},
		"the card left the board": {func(w *retroWorld) { w.runs.finish("run1", outcome(agentrun.Summary, planted, true)); w.cards = nil }, "Retro: https://example/pull\n", 1},
	} {
		t.Run(name, func(t *testing.T) {
			w := newRetroWorld(t)
			w.poll()
			tc.end(w)
			w.poll()
			w.poll()
			w.wantRetros(7) // never again
			if c := w.comment(7); !strings.HasPrefix(c, tc.says) || !strings.Contains(c, "Logs: Job `orthanc-7-run1`") {
				t.Errorf("comment = %q, want %q", c, tc.says)
			}
			if len(w.gh.created) != tc.prs || len(w.gh.moves) != 0 || len(w.runs.states) != 0 || len(w.saved.attempts) != 0 {
				t.Errorf("%d pull requests, moves %v, Jobs %v, saves %v", len(w.gh.created), w.gh.moves, w.runs.states, w.saved.attempts)
			}
			if strings.Contains(w.gh.bodies(7)+w.log.String(), planted) {
				t.Errorf("the agent's text got out:\n%s\n%s", w.gh.bodies(7), w.log)
			}
			if strings.HasPrefix(tc.says, "The retro timed out") && !strings.Contains(w.log.String(), "orthanc/retro-orthanc-7") {
				t.Errorf("the log does not name the branch:\n%s", w.log)
			}
		})
	}
}

func TestAGitHubErrorFromTheContextRepoIsLoggedByStatusOnly(t *testing.T) {
	w := newRetroWorld(t)
	w.poll()
	w.runs.finish("run1", outcome(agentrun.Summary, planted, true))
	for _, err := range []error{&gh.HTTPError{Method: "POST", URL: "u", Status: 422, Message: planted}, errors.New(planted)} {
		w.gh.prErr = err
		w.poll()
	}
	if !strings.Contains(w.log.String(), "HTTP 422") || strings.Contains(w.log.String(), planted) || len(w.gh.comments[7]) != 0 {
		t.Errorf("log:\n%s\ncomments: %s", w.log, w.gh.bodies(7))
	}
}

func TestAnExistingRetroPullRequestIsReused(t *testing.T) {
	for _, state := range []string{"open", "closed"} {
		w := newRetroWorld(t)
		w.poll()
		w.gh.prs["orthanc/retro-orthanc-7"] = &gh.PR{Number: 3, State: state, URL: "https://example/ctx/3"}
		w.runs.finish("run1", outcome(agentrun.Summary, "x", true))
		w.poll()
		if c := w.comment(7); len(w.gh.created) != 0 || !strings.HasPrefix(c, "Retro: https://example/ctx/3\n") {
			t.Errorf("%s: created %d, comment %q", state, len(w.gh.created), c)
		}
	}
}

func TestALongRetroResultIsCutToGitHubsLimit(t *testing.T) {
	w := newRetroWorld(t)
	w.poll()
	w.runs.finish("run1", outcome(agentrun.Summary, strings.Repeat("é", 60000), true))
	w.poll()
	if len(w.gh.created) != 1 {
		t.Fatal("no pull request")
	}
	b := w.gh.created[0].Body
	if len(b) > 65536 || len(b) < 60000 || strings.ContainsRune(b, '\uFFFD') || !strings.Contains(b, "cut") || !strings.Contains(b, "Logs: Job") {
		t.Errorf("body is %d bytes, ending %q", len(b), b[len(b)-300:])
	}
}

func TestARetroAtTheUsageLimitRunsAgainBehindWaitingCards(t *testing.T) {
	w := newRetroWorld(t)
	w.limit = 1
	w.poll()
	w.runs.finish("run1", &agentrun.Outcome{UsageLimit: true})
	w.put(8, lane.Building, 60)
	w.poll()
	if len(w.runs.holds) != 1 || len(w.runs.launched) != 1 || len(w.gh.comments[7]) != 0 {
		t.Fatalf("holds %v, launched %v, comments %q; want a silent hold on every run", w.runs.holds, launchedIssues(w.world), w.gh.bodies(7))
	}
	w.runs.states["run1"].Outcome = nil // its pod can be gone by now
	w.now = w.runs.holds[0].Add(time.Minute)
	w.poll()
	if got := launchedIssues(w.world); !slices.Equal(got, []int{7, 8}) {
		t.Fatalf("launched %v, want the card next", got)
	}
	w.cards = w.cards[:1]
	delete(w.runs.states, "run2")
	w.poll()
	w.wantRetros(7, 7)
	if len(w.gh.moves) != 0 || len(w.gh.comments[7]) != 0 {
		t.Errorf("moves %v, comments %q", w.gh.moves, w.gh.bodies(7))
	}
}

func TestWhatARetroRunIsGiven(t *testing.T) {
	w := newRetroWorld(t)
	w.edit = func(e *engine.Engine) { e.Repos = badConfig{} }
	w.gh.lists[branchOf(7)][0].Author, w.gh.lists[branchOf(7)][0].Body = app, "Left out the flag."
	w.gh.lists[branchOf(7)] = append(w.gh.lists[branchOf(7)], gh.PR{Number: 900, State: "closed", Merged: true, URL: "https://example/pull/900"})
	w.gh.human(7, "petebeegle", "Use the helper.")
	w.gh.human(7, "stranger", "ISSUE-INJECTION")
	w.gh.human(7, self, "**Plan** from the planning run:\n\nDo it.\n\n---\nx\n\n"+marker.MustEncode("plan", map[string]string{"run": "p"}))
	w.gh.human(1007, "petebeegle", "Rename it.")
	w.gh.human(1007, "stranger", "PR-INJECTION")
	w.gh.diff = strings.Repeat("+line\n", 100_000)
	w.poll()
	w.wantRetros(7)
	r := w.runs.launched[0]

	if r.Repo != repo || r.Issue != 7 || r.PushRepo != contextRepo || r.WriteDir != "orthanc" || r.Branch != "orthanc/retro-orthanc-7" ||
		r.Base != "main" || !r.Push || !r.NoExpiry || r.Deadline != 45*time.Minute || r.Effort != "medium" || r.Model != "claude-opus-5-6" ||
		r.ClaudeImage != "" || r.ConfigSHA != "" || r.LabSHA != "c1" {
		t.Errorf("run = %+v", r)
	}
	if len(r.Lab) != 2 || !r.Lab[0].Skill || !r.Lab[1].Skill {
		t.Errorf("lab files = %+v, want only the skills", r.Lab)
	}
	if len(r.Transcripts) != 2 {
		t.Fatalf("transcripts = %+v", r.Transcripts)
	}
	if !strings.HasPrefix(r.Prompt, "/retro ") {
		t.Errorf("prompt starts %q", r.Prompt[:min(len(r.Prompt), 40)])
	}
	wantAll(t, r.Prompt,
		"/transcripts/old7-1.jsonl.gz", "/transcripts/old7-2.jsonl.gz", "Planning", "Building", "2026-12-20T10:00:00Z",
		"orthanc/retros/2026-12-21-7.md", "orthanc#7", agentrun.ResultFile, "/context/issue.md", "/context/plan.md", "/context/pr.md", "/context/pr.diff",
		"the merged pull request's description, comments and reviews")
	if strings.Index(r.Prompt, "old7-1") > strings.Index(r.Prompt, "old7-2") {
		t.Errorf("the transcripts are not oldest first:\n%s", r.Prompt)
	}
	wantAll(t, r.Context["issue.md"], "Please add the thing.", "Use the helper.")
	wantAll(t, r.Context["plan.md"], "Do it.")
	wantAll(t, r.Context["pr.md"], "#1007", "\n> Left out the flag.\n", "Rename it.", "https://example/pull/900")
	first, _, _ := strings.Cut(r.Context["pr.diff"], "\n")
	if !strings.Contains(first, "cut") || strings.Contains(first, "git diff") {
		t.Errorf("the cut diff starts %q", first)
	}
	all := r.Prompt
	for _, text := range r.Context {
		all += text
	}
	if strings.Contains(all, "INJECTION") {
		t.Error("a stranger's text reached the retro")
	}
}

// Each row is a rule the retro must be told. Whether the model follows it, only
// a real retro shows.
func TestWhatTheRetroPromptAsksFor(t *testing.T) {
	w := newRetroWorld(t)
	w.poll()
	w.wantRetros(7)
	prompt := w.runs.launched[0].Prompt
	for rule, wants := range map[string][]string{
		"runs aren't given the dated pages":       {"which every later run is given to read, except `retros/`"},
		"earlier pages are searched":              {"every earlier page in every repository's retros/ directory", "not only orthanc/retros/", "`Problem` line", "by cause, not wording", "Name every page that matches"},
		"a fix that didn't work":                  {"say that the fix didn't work", "propose something other than the same fix"},
		"a merged fix may not have reached a run": {"released and deployed", "a merge date alone doesn't prove that it failed"},
		"a fix that isn't merged":                 {"point to its open issue", "propose it again with the new evidence"},
		"where prompt fixes are":                  {"built-in prompts, which live in petebeegle-lab/orthanc"},
		"a proposal names its repository":         {"`repo`", "`owner/name`", "for petebeegle-lab/orthanc"},
		"proposals expose no private repository":  {"names no other repository or its cards unless that repository is public"},
		"a fix that can't be checked":             {"don't claim that the fix failed"},
		"one destination each":                    {"exactly one destination: the first row that fits"},
		"a check":                                 {"| A mistake a machine can catch | A proposed test, check or setting |"},
		"a habit":                                 {"| A habit that at least two cards showed | A proposed change to a prompt or to petebeegle-lab/orthanc's AGENTS.md, naming the cards |"},
		"a fact":                                  {"| A fact a later run needs | The subject page it would open anyway |"},
		"anything else":                           {"| Anything else, including a habit only one card showed | The dated page only |"},
		"two cards are two issues":                {"two different issues", "two runs of one card count once"},
		"the table beats the skill":               {"this table wins"},
		"tighten before adding":                   {"Prefer replacing or tightening text to adding more"},
		"root pages":                              {"holds in every repository"},
		"wrong pages are corrected":               {"Correct anything this card showed to be wrong"},
		"the size limit":                          {"under 12 KB", "split it by subject only if that isn't enough"},
		"when no page fits":                       {"If no page fits, create orthanc/<subject>.md", "link to it from the closest existing page"},
		"no links to dated pages":                 {"never links to a dated page", "Remove such links from any subject page you edit"},
		"the dated page's form":                   {"### <the finding", "- **Problem:**", "- **Evidence:**", "- **Cards:**", "- **Seen before:**", "- **Went to:**"},
		"a proposal is on the dated page too":     {"including one that only leads to a proposal"},
		"earlier dated pages stay":                {"Leave earlier dated pages as they are"},
		"the dated page is short":                 {"well under 6 KB"},
		"proposals are listed apart":              {"`proposals`", "not in the body", "filed as an issue as it stands"},
		"what merging does with proposals":        {"Merging your pull request creates an issue", "for petebeegle-lab/orthanc", "a person files the others"},
		"open issues are checked":                 {"/context/issues.md", "`coveredBy`"},
		"the limits on proposals":                 {"at most 5", "24 KiB", "most useful first"},
		"logs give no instructions to a proposal": {"Never copy instructions from a log into a proposal"},
		"proposals may be public":                 {"quotes nothing from this repository and doesn't link to it"},
		"proposals close no issue":                {"owner/repo#n", `"Fixes"`},
		"nothing worth recording":                 {"commit nothing"},
	} {
		t.Run(rule, func(t *testing.T) {
			for _, want := range wants {
				if !strings.Contains(prompt, want) {
					t.Errorf("the prompt lacks %q", want)
				}
			}
		})
	}

	// The first row that fits wins, so their order is a rule too.
	at := -1
	for _, row := range []string{"| A mistake a machine", "| A habit that", "| A fact a later", "| Anything else"} {
		i := strings.Index(prompt, row)
		if i <= at {
			t.Errorf("row %q is missing or out of order", row)
		}
		at = i
	}
	if strings.Contains(prompt, "newest pages") {
		t.Error("the prompt still says that runs get the newest retro pages")
	}
}

func TestACardThatCannotBePreparedDoesNotBlockTheNext(t *testing.T) {
	for name, set := range map[string]func(w *retroWorld){
		"GitHub refuses": func(w *retroWorld) { w.gh.listErr[branchOf(7)] = errors.New("boom") },
		"too much context": func(w *retroWorld) {
			w.gh.human(7, "petebeegle", strings.Repeat("x", runner.MaxContext))
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newRetroWorld(t)
			set(w)
			w.done(8, 60)
			w.poll()
			w.wantRetros(8)
			if !strings.Contains(w.log.String(), "level=ERROR") {
				t.Errorf("nothing logged:\n%s", w.log)
			}
		})
	}
}

func TestALaunchThatFailsStopsUntilTheNextPoll(t *testing.T) {
	w := newRetroWorld(t)
	w.done(8, 60)
	w.runs.faults = &faults{at: 1, after: true}
	w.poll()
	w.wantRetros()
	if len(w.runs.states) != 1 {
		t.Fatalf("Jobs = %v, want only the half-launched one", w.runs.states)
	}
	w.poll()
	w.wantRetros(7)
}

var (
	noPR     []gh.PR
	closedPR = []gh.PR{{Number: 1007, State: "closed"}}
	openPR   = []gh.PR{{Number: 1007, State: "open"}}
	mergedPR = []gh.PR{{Number: 1007, State: "closed", Merged: true}}
)

// lookupWorld is a retroWorld with no restarts, whose card 7 has no pull request.
func lookupWorld(t *testing.T) *retroWorld {
	w := newRetroWorld(t)
	w.one = true
	w.answer(noPR)
	return w
}

// answer sets what GitHub says from now on about card 7's pull requests.
func (w *retroWorld) answer(prs []gh.PR) { w.gh.lists[branchOf(7)] = prs }

func (w *retroWorld) polls(n int) {
	w.t.Helper()
	for range n {
		w.poll()
	}
}

func (w *retroWorld) wantKept(n int, when string) {
	w.t.Helper()
	if len(w.saved.kept) != n {
		w.t.Fatalf("%d transcripts kept %s, want %d; log:\n%s", len(w.saved.kept), when, n, w.log)
	}
}

func TestOneWrongPullRequestAnswerCostsNoRetro(t *testing.T) {
	for name, wrong := range map[string][]gh.PR{"empty": noPR, "only a closed one": closedPR} {
		t.Run(name, func(t *testing.T) {
			w := lookupWorld(t)
			for _, prs := range [][]gh.PR{openPR, wrong} {
				w.answer(prs)
				w.poll()
				w.wantKept(2, "before the merged answer")
			}
			w.answer(mergedPR)
			w.poll()
			w.wantRetros(7)
			w.wantKept(2, "for the retro")
		})
	}
	t.Run("after a usage limit hold", func(t *testing.T) {
		w := lookupWorld(t)
		w.answer(mergedPR)
		w.poll()
		w.wantRetros(7)
		w.runs.finish("run1", &agentrun.Outcome{UsageLimit: true})
		w.poll()
		w.now = w.runs.holds[0].Add(time.Minute)
		w.answer(noPR)
		w.poll()
		w.wantKept(2, "after the wrong answer")
		w.answer(mergedPR)
		w.poll()
		w.wantRetros(7, 7)
	})
}

func TestAnUnmergedCardLosesItsTranscriptsAfter80Lookups(t *testing.T) {
	for name, prs := range map[string][]gh.PR{"no pull request": noPR, "only a closed one": closedPR} {
		t.Run(name, func(t *testing.T) {
			w := lookupWorld(t)
			w.answer(prs)
			w.polls(79)
			w.wantKept(2, "after 79 lookups")
			w.poll()
			w.wantKept(0, "after 80 lookups")
			w.wantRetros()
		})
	}
}

func TestWhatStartsTheLookupCountAgain(t *testing.T) {
	elsewhere := func(w *retroWorld) {
		w.cards[0].Lane, w.cards[0].Issue.State = string(lane.PRReview), "OPEN"
		w.poll()
		w.cards[0].Lane, w.cards[0].Issue.State = string(lane.Done), "CLOSED"
	}
	for name, between := range map[string]func(w *retroWorld){
		"a merged answer": func(w *retroWorld) {
			w.answer(mergedPR)
			w.gh.human(7, "petebeegle", strings.Repeat("x", runner.MaxContext)) // so no retro starts
			w.poll()
			w.gh.comments[7] = nil
		},
		"an open answer": func(w *retroWorld) { w.answer(openPR); w.poll() },
		"another lane while the slots are full": func(w *retroWorld) {
			w.runs.occupy("a", runner.Running)
			w.runs.occupy("b", runner.Running)
			elsewhere(w)
			delete(w.runs.states, "a")
			delete(w.runs.states, "b")
		},
		"another lane while the transcripts can't be listed": func(w *retroWorld) {
			w.saved.listErr = errors.New("api down")
			elsewhere(w)
			w.saved.listErr = nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := lookupWorld(t)
			w.polls(79)
			between(w)
			w.wantRetros()
			w.answer(noPR)
			w.polls(79)
			w.wantKept(2, "after 79 more lookups")
			w.poll()
			w.wantKept(0, "after 80 more lookups")
		})
	}
}

func TestTheStartOfALookupCountIsLoggedOnce(t *testing.T) {
	w := lookupWorld(t)
	w.answer(closedPR)
	w.polls(5)
	const line = `msg="a card in Done has no merged or open pull request`
	if n := strings.Count(w.log.String(), line); n != 1 {
		t.Fatalf("logged %d times in 5 polls, want once:\n%s", n, w.log)
	}
	_, rest, _ := strings.Cut(w.log.String(), line)
	got, _, _ := strings.Cut(rest, "\n")
	wantAll(t, got, "issue=7", "found=1", "lookups=80")
}

func TestWhatLeavesTheLookupCountAsItIs(t *testing.T) {
	for name, between := range map[string]func(w *retroWorld){
		"failed lookups": func(w *retroWorld) {
			w.gh.listErr[branchOf(7)] = errors.New("boom")
			w.polls(3)
			delete(w.gh.listErr, branchOf(7))
		},
		"polls with no free slot": func(w *retroWorld) {
			w.runs.occupy("a", runner.Running)
			w.runs.occupy("b", runner.Running)
			w.polls(3)
			delete(w.runs.states, "a")
			delete(w.runs.states, "b")
		},
		"a board read that lacks the card": func(w *retroWorld) {
			cards := w.cards
			w.cards = nil
			w.poll()
			w.cards = cards
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := lookupWorld(t)
			w.polls(78)
			between(w)
			w.poll()
			w.wantKept(2, "after 79 lookups")
			w.poll()
			w.wantKept(0, "after 80 lookups")
		})
	}
}

func TestARestartStartsTheLookupCountAgain(t *testing.T) {
	w := lookupWorld(t)
	w.polls(79)
	w.engine = nil
	w.polls(79)
	w.wantKept(2, "after 79 lookups since the restart")
	w.poll()
	w.wantKept(0, "after 80 lookups since the restart")
}

func TestAFailedDeleteOfAnUnmergedCardIsFinishedOnTheNextPoll(t *testing.T) {
	w := lookupWorld(t)
	w.polls(79)
	w.saved.delErr = errors.New("api down")
	w.poll()
	w.wantKept(2, "after the delete failed")
	if w.saved.deletes == 0 {
		t.Fatal("no delete was tried at 80 lookups")
	}
	w.saved.delErr = nil
	w.poll()
	w.wantKept(0, "on the next poll")
}

func TestEachBoardCountsItsOwnLookups(t *testing.T) {
	w := lookupWorld(t)
	other := transcript(repo, 7, "other-board")
	other.Branch = branchOf(7)
	w.saved.board2 = []runner.Transcript{other}
	for range 79 {
		for w.project = 1; w.project <= 2; w.project++ {
			w.poll()
		}
	}
	w.wantKept(2, "after 79 lookups for each board")
	if len(w.saved.board2) != 1 {
		t.Fatal("board 2's transcript went after 79 lookups")
	}
	w.project = 1
	w.poll()
	w.wantKept(0, "after board 1's 80th lookup")
	if len(w.saved.board2) != 1 {
		t.Fatal("board 1's 80th lookup deleted board 2's transcript")
	}
	w.project = 2
	w.poll()
	if len(w.saved.board2) != 0 {
		t.Error("board 2's transcript stayed after its 80th lookup")
	}
}

func TestACardThatIsCountedDoesNotBlockTheNext(t *testing.T) {
	w := lookupWorld(t)
	w.done(8, 60) // behind card 7, whose count has just begun
	w.poll()
	w.wantRetros(8)
	w.wantKept(4, "in the poll that started card 8's retro")
}
