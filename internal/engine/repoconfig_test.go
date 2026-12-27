package engine_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/repoconfig"
)

type fakeConfigs struct {
	loaded repoconfig.Loaded
	err    error
	loads  int
}

func (f *fakeConfigs) Load(context.Context, string) (repoconfig.Loaded, error) {
	f.loads++
	return f.loaded, f.err
}

func configWorld(t *testing.T, l repoconfig.Loaded) (*world, *fakeConfigs, *fakeMetrics) {
	w, m := metricsWorld(t)
	c := &fakeConfigs{loaded: l}
	w.eng.Repos = c
	return w, c, m
}

func invalid(sha string) repoconfig.Loaded {
	return repoconfig.Loaded{SHA: sha, Err: errors.New(".github/orthanc.yaml: field extra not found")}
}

func TestAnInvalidRepoConfigHoldsBackLaunches(t *testing.T) {
	w, _, m := configWorld(t, invalid("s1"))
	w.at(lane.Ready, "petebeegle")

	w.poll()

	if len(w.gh.moves) != 0 || len(w.runs.launched) != 0 {
		t.Errorf("moves %v, launched %d: the card must wait in Ready", w.gh.moves, len(w.runs.launched))
	}
	if !strings.Contains(w.log.String(), "invalid repo config") {
		t.Errorf("the log does not say why the card waits:\n%s", w.log)
	}
	if len(m.valid) != 1 || m.valid[0].valid {
		t.Errorf("gauge calls = %+v, want one invalid", m.valid)
	}
}

func TestAnInvalidRepoConfigHoldsBackBuildingAndRetries(t *testing.T) {
	w, c, _ := configWorld(t, repoconfig.Loaded{SHA: "s1"})
	w.at(lane.Building, "petebeegle")
	w.poll()
	w.runs.fail("run1", "boom")
	c.loaded = invalid("s2")

	w.poll()
	w.poll()

	if len(w.runs.launched) != 1 {
		t.Errorf("launched %d runs, want the retry to wait", len(w.runs.launched))
	}
}

func TestTheConfigErrorIsLoggedOncePerSHA(t *testing.T) {
	w, c, _ := configWorld(t, invalid("s1"))
	w.at(lane.Ready, "petebeegle")
	count := func() int { return strings.Count(w.log.String(), "level=ERROR msg=\"invalid repo config\"") }

	w.poll()
	w.poll()
	if count() != 1 {
		t.Fatalf("logged %d times across two polls of one SHA:\n%s", count(), w.log)
	}
	c.loaded = invalid("s2")
	w.poll()
	if count() != 2 {
		t.Errorf("logged %d times after the SHA changed, want 2", count())
	}
}

func TestAFixedConfigLetsTheCardGo(t *testing.T) {
	w, c, m := configWorld(t, invalid("s1"))
	w.at(lane.Ready, "petebeegle")
	w.poll()
	c.loaded = repoconfig.Loaded{SHA: "s2"}
	w.poll()
	if len(w.runs.launched) != 1 {
		t.Fatalf("launched %d runs after the fix", len(w.runs.launched))
	}
	if last := m.valid[len(m.valid)-1]; !last.valid {
		t.Errorf("gauge = %+v, want valid", last)
	}
}

func TestARunFinishesWhileTheConfigIsInvalid(t *testing.T) {
	w, c, _ := configWorld(t, repoconfig.Loaded{SHA: "s1"})
	w.at(lane.Planning, "petebeegle")
	w.poll()
	c.loaded = invalid("s2")
	w.runs.finish("run1", outcome(agentrun.Plan, "1. Do it.", false))

	w.poll()

	if w.card.Lane != string(lane.PlanReview) || !strings.Contains(w.gh.bodies(7), "1. Do it.") {
		t.Errorf("lane %q, comments %s: the finished run should still land", w.card.Lane, w.gh.bodies(7))
	}
}

func TestAConfigThatCannotBeReadHoldsBackLaunches(t *testing.T) {
	w, c, _ := configWorld(t, repoconfig.Loaded{})
	c.err = errors.New("github is down")
	w.at(lane.Ready, "petebeegle")
	w.poll()
	if len(w.runs.launched) != 0 || len(w.gh.moves) != 0 {
		t.Errorf("launched with settings unknown")
	}
	c.err = nil
	w.poll()
	if len(w.runs.launched) != 1 {
		t.Errorf("did not launch once the settings could be read")
	}
}

func TestARunTakesTheRepoSettings(t *testing.T) {
	img := "ghcr.io/o/r-agent@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	w, _, _ := configWorld(t, repoconfig.Loaded{
		SHA: "s1",
		Settings: repoconfig.Settings{
			AgentImage: img,
			Lanes: map[lane.Lane]repoconfig.LaneSettings{
				lane.Building: {Model: "sonnet", Timeout: 20 * time.Minute},
			},
		},
		Prompts: map[lane.Lane]string{lane.Building: "Run gofmt."},
	})
	w.at(lane.Building, "petebeegle")
	w.poll()

	r := w.runs.launched[0]
	if r.Model != "sonnet" || r.Deadline != 20*time.Minute || r.ClaudeImage != img || r.ConfigSHA != "s1" {
		t.Errorf("run = %+v", r)
	}
	builtin := strings.Index(r.Prompt, agentrun.ResultFile)
	repoPart := strings.Index(r.Prompt, "## Repository instructions\n\nRun gofmt.")
	if builtin < 0 || repoPart < builtin || !strings.HasSuffix(r.Prompt, "Run gofmt.") {
		t.Errorf("the repo prompt is not appended after the built-in one:\n%s", r.Prompt)
	}
}

func TestPlanningKeepsTheDefaultsTheFileDoesNotSet(t *testing.T) {
	w, _, _ := configWorld(t, repoconfig.Loaded{SHA: "s1", Settings: repoconfig.Settings{
		Lanes: map[lane.Lane]repoconfig.LaneSettings{lane.Building: {Model: "sonnet"}},
	}})
	w.at(lane.Planning, "petebeegle")
	w.poll()
	r := w.runs.launched[0]
	if r.Model != "claude-opus-5-6" || r.Deadline != 45*time.Minute || r.ClaudeImage != "" || strings.Contains(r.Prompt, "Repository instructions") {
		t.Errorf("run = %+v", r)
	}
}

func TestAMissingPromptIsWarnedOncePerSHAAndSkipped(t *testing.T) {
	w, _, _ := configWorld(t, repoconfig.Loaded{SHA: "s1", MissingPrompts: []string{".github/orthanc/building.md"}})
	w.at(lane.Building, "petebeegle")
	w.poll()
	w.poll()
	if len(w.runs.launched) != 1 || strings.Contains(w.runs.launched[0].Prompt, "Repository instructions") {
		t.Errorf("run = %+v", w.runs.launched)
	}
	if n := strings.Count(w.log.String(), "repo prompt not found"); n != 1 {
		t.Errorf("warned %d times, want 1:\n%s", n, w.log)
	}
}

func TestATimeoutNamesTheJobsOwnDeadline(t *testing.T) {
	w := newWorld(t)
	w.eng.Timeouts = map[lane.Lane]time.Duration{lane.Building: 30 * time.Minute}
	w.at(lane.Building, "petebeegle")
	w.poll()
	w.runs.states["run1"].Deadline = 20 * time.Minute // what the Job was launched with
	w.runs.timeOut("run1")
	w.poll()
	if body := w.gh.bodies(7); !strings.Contains(body, "timed out after 20m") {
		t.Errorf("comment = %s", body)
	}
}

func TestEachLaneTakesItsEffortFromTheRepo(t *testing.T) {
	for _, l := range []lane.Lane{lane.Refining, lane.Planning, lane.Building} {
		w, _, _ := configWorld(t, repoconfig.Loaded{SHA: "s1", Settings: repoconfig.Settings{
			Lanes: map[lane.Lane]repoconfig.LaneSettings{l: {Effort: "xhigh"}},
		}})
		if r := w.start(l); r.Effort != "xhigh" || r.Model != "claude-opus-5-6" {
			t.Errorf("the %s run has effort %q, model %q", l, r.Effort, r.Model)
		}
	}
}
