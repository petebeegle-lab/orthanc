package agent_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agent"
	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

// timedOutWorld is a prepared workspace whose claude step was stopped at the
// time limit, with no result file.
func timedOutWorld(t *testing.T, st agentrun.ClaudeStatus) *world {
	t.Helper()
	w := newWorld(t)
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	st.TimedOut = true
	w.cfg.StatusFile = filepath.Join(w.workspace, "claude-status.json")
	b, _ := json.Marshal(st)
	writeFile(t, w.cfg.StatusFile, string(b))
	return w
}

func TestFinishPushesATimedOutRunsCommitsWithoutAResult(t *testing.T) {
	t.Parallel()
	w := timedOutWorld(t, agentrun.ClaudeStatus{Uncommitted: true})
	agentCommits(t, w, "a.txt", "partial\n", "feat: partial")
	head := git(t, w.cfg.RepoDir, "rev-parse", "HEAD")

	out := finishOutcome(t, w, false)

	if !out.TimedOut || !out.Uncommitted || !out.Pushed || out.Head != head || out.Result != nil || out.Error != "" {
		t.Errorf("outcome = %+v, want timed out and pushed at %s", out, head)
	}
	if got, _ := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); got != head {
		t.Errorf("remote branch = %q, want %q", got, head)
	}
}

func TestFinishPushesATimedOutRebuildToTheExistingBranch(t *testing.T) {
	t.Parallel()
	w := timedOutWorld(t, agentrun.ClaudeStatus{})
	agentCommits(t, w, "a.txt", "first\n", "feat: first")
	git(t, w.cfg.RepoDir, "push", "origin", "HEAD:refs/heads/"+w.cfg.Branch)
	agentCommits(t, w, "b.txt", "second\n", "feat: second")
	head := git(t, w.cfg.RepoDir, "rev-parse", "HEAD")

	if out := finishOutcome(t, w, false); !out.TimedOut || !out.Pushed {
		t.Errorf("outcome = %+v, want timed out and pushed", out)
	}
	if got, _ := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); got != head {
		t.Errorf("remote branch = %q, want %q", got, head)
	}
}

func TestFinishPushesNothingForATimedOutRunWithoutCommits(t *testing.T) {
	t.Parallel()
	w := timedOutWorld(t, agentrun.ClaudeStatus{Uncommitted: true})

	out := finishOutcome(t, w, false)

	if !out.TimedOut || !out.Uncommitted || out.Pushed || out.Error != "" {
		t.Errorf("outcome = %+v, want timed out with nothing pushed", out)
	}
	if _, ok := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); ok {
		t.Error("a branch was pushed with no commits")
	}
}

func TestFinishStillChecksATimedOutRunsCommits(t *testing.T) {
	t.Parallel()
	t.Run("a secret", func(t *testing.T) {
		t.Parallel()
		w := timedOutWorld(t, agentrun.ClaudeStatus{Uncommitted: true})
		w.cfg.Secrets = []string{"sk-ant-oat01-verysecret"}
		agentCommits(t, w, "a.txt", "sk-ant-oat01-verysecret\n", "feat: oops")

		out := finishOutcome(t, w, true)

		if !out.TimedOut || !out.Uncommitted || out.Pushed || !strings.Contains(out.Error, "contain a secret") {
			t.Errorf("outcome = %+v, want timed out and refused for a secret", out)
		}
		if _, ok := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); ok {
			t.Error("the secret was pushed")
		}
	})
	t.Run("rewritten history", func(t *testing.T) {
		t.Parallel()
		w := timedOutWorld(t, agentrun.ClaudeStatus{})
		agentCommits(t, w, "a.txt", "first\n", "feat: first")
		git(t, w.cfg.RepoDir, "push", "origin", "HEAD:refs/heads/"+w.cfg.Branch)
		before, _ := remoteHas(t, w, "refs/heads/"+w.cfg.Branch)
		git(t, w.cfg.RepoDir, "commit", "--amend", "-m", "feat: rewritten")

		out := finishOutcome(t, w, true)

		if !out.TimedOut || out.Pushed || !strings.Contains(out.Error, "rewrite history") {
			t.Errorf("outcome = %+v, want timed out and refused for rewriting history", out)
		}
		if after, _ := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); after != before {
			t.Errorf("remote branch moved from %s to %s", before, after)
		}
	})
}

func TestFinishIgnoresATimedOutRunsResult(t *testing.T) {
	t.Parallel()
	w := timedOutWorld(t, agentrun.ClaudeStatus{})
	agentCommits(t, w, "a.txt", "partial\n", "feat: partial")
	writeResult(t, w, agentrun.Summary, "all done")

	if out := finishOutcome(t, w, false); !out.TimedOut || out.Result != nil || !out.Pushed {
		t.Errorf("outcome = %+v, want timed out, pushed, and no result", out)
	}
}

func TestFinishPushesNothingForATimedOutPlanningRun(t *testing.T) {
	t.Parallel()
	w := timedOutWorld(t, agentrun.ClaudeStatus{})
	w.cfg.Push = false
	agentCommits(t, w, "a.txt", "partial\n", "feat: partial")

	if out := finishOutcome(t, w, false); !out.TimedOut || out.Pushed {
		t.Errorf("outcome = %+v, want timed out and not pushed", out)
	}
	if _, ok := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); ok {
		t.Error("a planning run pushed its branch")
	}
}

func TestFinishHoldsARunThatHitBothLimits(t *testing.T) {
	t.Parallel()
	for _, save := range []bool{false, true} {
		w := timedOutWorld(t, agentrun.ClaudeStatus{UsageLimit: true, Uncommitted: true})
		w.cfg.SaveUnfinished = save
		agentCommits(t, w, "a.txt", "partial\n", "feat: partial")

		if out := finishOutcome(t, w, false); !out.UsageLimit || out.TimedOut || out.Uncommitted != save || out.Pushed != save {
			t.Errorf("saving %v: outcome = %+v, want a usage-limit hold, not a timeout", save, out)
		}
	}
}

// claudeScript makes w's `claude` run body in sh. See shareClaude.
func claudeScript(t *testing.T, w *world, body string) {
	t.Helper()
	writeFile(t, filepath.Join(w.workspace, "claude.sh"), body+"\n")
}

// claudeWorld is a prepared workspace whose Claude is stopped after limit.
func claudeWorld(t *testing.T, limit time.Duration) *world {
	t.Helper()
	w := newWorld(t)
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	w.cfg.StopAt = time.Now().Add(limit)
	w.cfg.StopGrace = 200 * time.Millisecond
	return w
}

// returnsWithin fails the test when the claude step takes longer than limit,
// which is far below how long the fake scripts sleep.
func returnsWithin(t *testing.T, limit time.Duration, f func()) {
	t.Helper()
	start := time.Now()
	f()
	if d := time.Since(start); d > limit {
		t.Errorf("the claude step took %v, want under %v", d, limit)
	}
}

func TestRunClaudeStopsAtTheTimeLimit(t *testing.T) {
	t.Parallel()
	scripts := map[string]string{
		"exits when asked":                 "exec sleep 30",
		"ignores being asked":              "trap '' TERM; while :; do sleep 0.1; done",
		"a child still holds the output":   "sleep 30 & wait",
		"reports success after being told": "trap 'exit 0' TERM; while :; do sleep 0.1; done",
	}
	for name, body := range scripts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := claudeWorld(t, 500*time.Millisecond)
			claudeScript(t, w, body)
			returnsWithin(t, 10*time.Second, func() {
				if _, err := runClaude(t, w); err != nil {
					t.Errorf("RunClaude = %v, want nil so that finish runs", err)
				}
			})
			if s := readStatus(t, w); !s.TimedOut || s.Uncommitted {
				t.Errorf("status = %+v, want timed out with nothing uncommitted", s)
			}
		})
	}
}

func TestRunClaudeDoesNotStartOnceTheTimeHasPassed(t *testing.T) {
	t.Parallel()
	w := claudeWorld(t, -time.Minute)
	started := filepath.Join(t.TempDir(), "started")
	claudeScript(t, w, "touch "+started)

	if _, err := runClaude(t, w); err != nil {
		t.Errorf("RunClaude = %v, want nil so that finish runs", err)
	}

	if _, err := os.Stat(started); err == nil {
		t.Error("Claude was started after the time limit")
	}
	if s := readStatus(t, w); !s.TimedOut {
		t.Errorf("status = %+v, want timed out", s)
	}
}

func TestRunClaudeReportsWhatATimeoutLeftUncommitted(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"an edited file": "echo more >> README.md; exec sleep 30",
		"a new file":     "echo new > new.txt; exec sleep 30",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Claude has to start and change the file in this time.
			w := claudeWorld(t, 2*time.Second)
			claudeScript(t, w, body)
			if _, err := runClaude(t, w); err != nil {
				t.Fatal(err)
			}
			if s := readStatus(t, w); !s.TimedOut || !s.Uncommitted {
				t.Errorf("status = %+v, want timed out with uncommitted changes", s)
			}
		})
	}
}

func TestRunClaudeThatEndsInTimeIsNotATimeout(t *testing.T) {
	t.Parallel()
	t.Run("a crash", func(t *testing.T) {
		t.Parallel()
		w := claudeWorld(t, time.Hour)
		claudeScript(t, w, "echo dirty > new.txt; exit 3")
		if _, err := runClaude(t, w); err == nil {
			t.Error("RunClaude = nil for a crash")
		}
		if s := readStatus(t, w); s.TimedOut || s.Uncommitted {
			t.Errorf("status = %+v, want no timeout", s)
		}
	})
	t.Run("a success that left a child running", func(t *testing.T) {
		t.Parallel()
		w := claudeWorld(t, time.Hour)
		claudeScript(t, w, "sleep 30 &\nexit 0")
		returnsWithin(t, 10*time.Second, func() {
			if _, err := runClaude(t, w); err != nil {
				t.Errorf("RunClaude = %v, want nil: Claude itself succeeded", err)
			}
		})
		if s := readStatus(t, w); s.TimedOut {
			t.Errorf("status = %+v, want no timeout", s)
		}
	})
}

func TestRunClaudeStoppedFromOutsideIsNotATimeout(t *testing.T) {
	t.Parallel()
	w := claudeWorld(t, time.Hour)
	claudeScript(t, w, "exec sleep 30")
	w.cfg.StatusFile = filepath.Join(w.workspace, "claude-status.json")
	prompt := filepath.Join(w.workspace, "prompt.md")
	writeFile(t, prompt, "do it")
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(300*time.Millisecond, cancel)

	returnsWithin(t, 10*time.Second, func() {
		if err := agent.RunClaude(ctx, w.cfg, prompt, "", "", io.Discard, io.Discard); err == nil {
			t.Error("RunClaude = nil for a cancelled run")
		}
	})

	if s := readStatus(t, w); s.TimedOut {
		t.Errorf("status = %+v, want no timeout", s)
	}
}

func TestConfigReadsTheStopTime(t *testing.T) {
	t.Parallel()
	env := map[string]string{
		"ORTHANC_REMOTE": "https://example.com/r.git", "ORTHANC_BASE": "main", "ORTHANC_BRANCH": "orthanc/7",
	}
	getenv := func(k string) string { return env[k] }

	if c, err := agent.ConfigFromEnv(getenv); err != nil || !c.StopAt.IsZero() {
		t.Errorf("unset: StopAt = %v, %v; want none", c.StopAt, err)
	}
	env["ORTHANC_STOP_AT"] = "2026-12-26T10:42:00Z"
	want := time.Date(2026, 12, 26, 10, 42, 0, 0, time.UTC)
	if c, err := agent.ConfigFromEnv(getenv); err != nil || !c.StopAt.Equal(want) {
		t.Errorf("StopAt = %v, %v; want %v", c.StopAt, err, want)
	}
	env["ORTHANC_STOP_AT"] = "soon"
	if _, err := agent.ConfigFromEnv(getenv); err == nil || !strings.Contains(err.Error(), "ORTHANC_STOP_AT") {
		t.Errorf("err = %v, want the bad variable named", err)
	}
}
