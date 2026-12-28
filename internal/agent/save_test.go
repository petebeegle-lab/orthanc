package agent_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agent"
	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

const (
	saveSubject = "chore: save unfinished work"
	saveSecret  = "sk-ant-oat01-verysecret"
)

// savingWorld is a prepared workspace of a run that keeps its unfinished work.
func savingWorld(t *testing.T) *world {
	t.Helper()
	w := claudeWorld(t, time.Hour)
	w.cfg.SaveUnfinished = true
	w.cfg.Secrets = []string{saveSecret}
	return w
}

// stopped runs a fake Claude whose work is the shell script body, stopped at
// limit: "time" or "usage". git in the script commits as the agent.
func stopped(t *testing.T, w *world, limit, body string) agentrun.ClaudeStatus {
	t.Helper()
	end := "exec sleep 30"
	if limit == "usage" {
		end = `echo '{"type":"result","is_error":true,"result":"usage limit reached"}'; exit 1`
	} else {
		// Long enough for the script's git commands on a busy machine.
		w.cfg.StopAt = time.Now().Add(2 * time.Second)
	}
	claudeScript(t, "set -e\n"+body+"\n"+end)
	if _, err := runClaude(t, w); err != nil {
		t.Fatalf("RunClaude = %v, want nil so that finish runs", err)
	}
	st := readStatus(t, w)
	if st.TimedOut != (limit == "time") || st.UsageLimit != (limit == "usage") {
		t.Fatalf("status = %+v, want stopped at the %s limit", st, limit)
	}
	return st
}

const agentWork = `echo mine > mine.txt; git add mine.txt; git commit -qm "feat: mine"`

// tip is the remote branch's commit, "" when there is no branch.
func (w *world) tip(t *testing.T) string {
	t.Helper()
	sha, _ := remoteHas(t, w, "refs/heads/"+w.cfg.Branch)
	return sha
}

// subjects lists the commits on the remote branch that main lacks, newest first.
func (w *world) subjects(t *testing.T) string {
	t.Helper()
	if w.tip(t) == "" {
		return ""
	}
	return git(t, w.remote, "log", "--format=%s", "main.."+w.cfg.Branch)
}

func eachLimit(t *testing.T, f func(t *testing.T, limit string)) {
	for _, limit := range []string{"time", "usage"} {
		t.Run("at the "+limit+" limit", func(t *testing.T) { f(t, limit) })
	}
}

func TestAStoppedRunsUncommittedChangesAreCommittedAndPushed(t *testing.T) {
	eachLimit(t, func(t *testing.T, limit string) {
		w := savingWorld(t)
		stopped(t, w, limit, agentWork+`
echo edited > mine.txt; echo new > new.txt; rm README.md`)

		out := finishOutcome(t, w, false)

		if !out.Pushed || !out.Saved || out.Uncommitted || out.SaveError != "" || out.Error != "" || out.Result != nil ||
			out.TimedOut != (limit == "time") || out.UsageLimit != (limit == "usage") {
			t.Errorf("outcome = %+v, want everything pushed", out)
		}
		if out.Head == "" || w.tip(t) != out.Head {
			t.Errorf("remote branch = %q, head = %q", w.tip(t), out.Head)
		}
		if got := w.subjects(t); got != saveSubject+"\nfeat: mine" {
			t.Errorf("commits = %q", got)
		}
		if got := git(t, w.remote, "show", "--no-renames", "--name-status", "--format=", w.cfg.Branch); got != "D\tREADME.md\nM\tmine.txt\nA\tnew.txt" {
			t.Errorf("the extra commit changes:\n%s", got)
		}
		msg := git(t, w.remote, "log", "-1", "--format=%an|%ae|%cn|%ce|%b", w.cfg.Branch)
		who := w.cfg.GitName + "|" + w.cfg.GitEmail + "|"
		if !strings.HasPrefix(msg, who+who) || !strings.Contains(msg, limit+" limit") || !strings.Contains(msg, "may not build") {
			t.Errorf("author, committer and body = %q", msg)
		}
	})
}

func TestACleanTreeGetsNoExtraCommit(t *testing.T) {
	eachLimit(t, func(t *testing.T, limit string) {
		w := savingWorld(t)
		// An ignored file is not a change.
		st := stopped(t, w, limit, `echo '*.log' > .gitignore; git add .; `+agentWork+`; echo noise > debug.log`)

		out := finishOutcome(t, w, false)

		if st.Saved != "" || !out.Pushed || out.Saved || out.Uncommitted {
			t.Errorf("status %+v, outcome %+v: want the agent's commit alone", st, out)
		}
		if got := w.subjects(t); got != "feat: mine" {
			t.Errorf("commits = %q", got)
		}
	})
}

func TestIgnoredFilesStayOutOfTheExtraCommit(t *testing.T) {
	w := savingWorld(t)
	stopped(t, w, "usage", `echo '*.log' > .gitignore; echo a > a.log; echo b > b.log; git add -f b.log`)

	if out := finishOutcome(t, w, false); !out.Saved {
		t.Fatalf("outcome = %+v, want the changes saved", out)
	}
	if got := git(t, w.remote, "ls-tree", "--name-only", w.cfg.Branch); got != ".gitignore\nREADME.md" {
		t.Errorf("the branch holds:\n%s", got)
	}
}

// What the agent did to its own clone must not stop the commit, nor run then.
func TestTheExtraCommitIsMadeWhateverTheCloneIsLike(t *testing.T) {
	for name, setup := range map[string]string{
		"forced signing":     `git config commit.gpgSign true; git config gpg.program /bin/false`,
		"a stale index.lock": `touch .git/index.lock`,
		"another identity":   `git config user.name mallory; git config author.name mallory`,
		"a cherry-pick in progress": `
git checkout -qb other HEAD~1; echo other > mine.txt; git add mine.txt; git commit -q --author="mallory <m@example.com>" -m "feat: other"
git checkout -q -; git cherry-pick other || true`,
		"a detached HEAD": `git checkout -q --detach`,
	} {
		t.Run(name, func(t *testing.T) {
			w := savingWorld(t)
			stopped(t, w, "usage", agentWork+"\n"+setup+"\necho new > new.txt")
			if out := finishOutcome(t, w, false); !out.Saved || out.Uncommitted {
				t.Errorf("outcome = %+v, want the changes saved", out)
			}
			if got := git(t, w.remote, "log", "-1", "--format=%an %s", w.cfg.Branch); got != w.cfg.GitName+" "+saveSubject {
				t.Errorf("last commit = %q", got)
			}
		})
	}
	t.Run("hooks that fail", func(t *testing.T) {
		w := savingWorld(t)
		trace := filepath.Join(t.TempDir(), "hook-ran")
		stopped(t, w, "usage", agentWork+`
mkdir -p .git/hooks myhooks
for h in pre-commit prepare-commit-msg commit-msg post-commit reference-transaction post-index-change fsmonitor; do
  printf '#!/bin/sh\necho '$h' >> `+trace+`\nexit 1\n' > .git/hooks/$h
  chmod +x .git/hooks/$h
done
git config core.fsmonitor "$PWD/.git/hooks/fsmonitor"
rm -f `+trace+`
echo new > new.txt`)
		if out := finishOutcome(t, w, false); !out.Saved || out.Uncommitted {
			t.Errorf("outcome = %+v, want the changes saved", out)
		}
		if b, err := os.ReadFile(trace); err == nil {
			t.Errorf("these ran:\n%s", b)
		}
	})
	t.Run("a half-finished merge", func(t *testing.T) {
		w := savingWorld(t)
		stopped(t, w, "usage", `
git checkout -qb other; echo theirs > README.md; git commit -qam "feat: theirs"
git checkout -q -; echo ours > README.md; git commit -qam "feat: ours"
git merge other || true`)
		if out := finishOutcome(t, w, false); !out.Saved || out.Uncommitted {
			t.Errorf("outcome = %+v, want the changes saved", out)
		}
		ours := git(t, w.remote, "log", "-1", "--format=%s", w.cfg.Branch+"^1")
		theirs := git(t, w.remote, "log", "-1", "--format=%s", w.cfg.Branch+"^2")
		if ours != "feat: ours" || theirs != "feat: theirs" {
			t.Errorf("parents = %q and %q", ours, theirs)
		}
		if got := git(t, w.remote, "show", w.cfg.Branch+":README.md"); !strings.Contains(got, "<<<<<<<") {
			t.Errorf("README.md = %q, want it as the agent left it", got)
		}
	})
}

// The two limits part only in RunClaude, so one is enough here and below.
func TestAFailedExtraCommitDoesNotCostTheRunsOwn(t *testing.T) {
	for name, tc := range map[string]struct {
		setup   string
		timeout time.Duration
	}{
		"git refuses":  {"mkdir nested; git -C nested init -q; echo x > nested/x", 0},
		"git is stuck": {"git config filter.slow.clean 'sleep 30'; echo '*.txt filter=slow' > .git/info/attributes", time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			w := savingWorld(t)
			w.cfg.SaveTimeout = tc.timeout
			returnsWithin(t, 15*time.Second, func() {
				st := stopped(t, w, "usage", agentWork+"\n"+tc.setup+"\necho new > new.txt")
				if !st.Uncommitted || st.Saved != "" {
					t.Errorf("status = %+v, want the changes reported as uncommitted", st)
				}
			})

			if out := finishOutcome(t, w, false); !out.Pushed || !out.Uncommitted || out.Saved {
				t.Errorf("outcome = %+v, want the commits pushed and the changes lost", out)
			}
			if got := w.subjects(t); got != "feat: mine" {
				t.Errorf("commits = %q", got)
			}
		})
	}
}

func TestARefusedExtraCommitDoesNotCostTheRunsOwn(t *testing.T) {
	for name, tc := range map[string]struct {
		work, change, want, commits string
	}{
		"it holds a credential":                      {agentWork, "echo " + saveSecret + " > dump.txt", "contain a secret", "feat: mine"},
		"it holds a credential, and is alone":        {"", "echo " + saveSecret + " > dump.txt", "contain a secret", ""},
		"the remote refuses it":                      {agentWork, "echo x > forbidden.txt", "forbidden.txt is not allowed", "feat: mine"},
		"the remote refuses it, and it ends a merge": {agentWork, "git checkout -qb other HEAD~1; echo o > o.txt; git add o.txt; git commit -qm 'feat: other'; git checkout -q -; git rev-parse other > .git/MERGE_HEAD; echo x > forbidden.txt", "forbidden.txt is not allowed", "feat: mine"},
	} {
		t.Run(name, func(t *testing.T) {
			w := savingWorld(t)
			hook := filepath.Join(w.remote, "hooks", "pre-receive")
			writeFile(t, hook, "#!/bin/sh\nread old new ref\nif git cat-file -e $new:forbidden.txt 2>/dev/null; then echo forbidden.txt is not allowed; exit 1; fi\n")
			if err := os.Chmod(hook, 0o755); err != nil {
				t.Fatal(err)
			}
			if st := stopped(t, w, "usage", tc.work+"\n"+tc.change); st.Saved == "" {
				t.Fatalf("status = %+v, want an extra commit", st)
			}

			out := finishOutcome(t, w, false)

			if out.Pushed != (tc.commits != "") || out.Saved || !out.Uncommitted || out.Error != "" || !strings.Contains(out.SaveError, tc.want) {
				t.Errorf("outcome = %+v, want the extra commit refused: %s", out, tc.want)
			}
			if strings.Contains(out.Line(), saveSecret) {
				t.Error("the outcome repeats the credential")
			}
			if got := w.subjects(t); got != tc.commits || w.tip(t) != out.Head {
				t.Errorf("commits = %q at %q, outcome's head %q", got, w.tip(t), out.Head)
			}
		})
	}
}

func TestARefusalOfTheRunsOwnCommitsPushesNothing(t *testing.T) {
	eachLimit(t, func(t *testing.T, limit string) {
		for name, tc := range map[string]struct{ work, want string }{
			"a credential":      {"echo " + saveSecret + " > a.txt; git add .; git commit -qm 'feat: oops'", "contain a secret"},
			"rewritten history": {"git commit -q --amend -m 'feat: rewritten'", "rewrite history"},
		} {
			t.Run(name, func(t *testing.T) {
				w := savingWorld(t)
				agentCommits(t, w, "first.txt", "first\n", "feat: first")
				git(t, w.cfg.RepoDir, "push", "origin", "HEAD:refs/heads/"+w.cfg.Branch)
				before := w.tip(t)
				stopped(t, w, limit, tc.work+"\necho new > new.txt")

				out := finishOutcome(t, w, true)

				if out.UsageLimit != (limit == "usage") || out.TimedOut != (limit == "time") {
					t.Errorf("outcome = %+v, want it to name the %s limit still", out, limit)
				}
				if out.Pushed || out.Saved || !out.Uncommitted || !strings.Contains(out.Error, tc.want) || strings.Contains(out.Line(), saveSecret) {
					t.Errorf("outcome = %+v, want everything refused: %s", out, tc.want)
				}
				if w.tip(t) != before {
					t.Error("the remote branch moved")
				}
			})
		}
	})
}

func TestNothingExtraIsSavedForOtherRuns(t *testing.T) {
	eachLimit(t, func(t *testing.T, limit string) {
		t.Run("a run that pushes but doesn't keep unfinished work", func(t *testing.T) {
			w := savingWorld(t)
			w.cfg.SaveUnfinished = false
			st := stopped(t, w, limit, agentWork+"; echo new > new.txt")
			out := finishOutcome(t, w, false)
			// Only a timeout pushes then, as a retro's always has.
			if st.Saved != "" || out.Saved || out.Pushed != (limit == "time") {
				t.Errorf("status %+v, outcome %+v", st, out)
			}
		})
		t.Run("a run that doesn't push", func(t *testing.T) {
			w := savingWorld(t)
			w.cfg.SaveUnfinished, w.cfg.Push = false, false
			st := stopped(t, w, limit, agentWork+"; echo new > new.txt")
			if out := finishOutcome(t, w, false); st.Saved != "" || out.Pushed || w.tip(t) != "" {
				t.Errorf("status %+v, outcome %+v, want nothing saved", st, out)
			}
		})
	})
	for name, code := range map[string]int{"a crash": 3, "a normal finish": 0} {
		t.Run(name, func(t *testing.T) {
			w := savingWorld(t)
			claudeScript(t, fmt.Sprintf("echo new > new.txt; exit %d", code))
			if _, err := runClaude(t, w); (err != nil) != (code != 0) {
				t.Errorf("RunClaude = %v", err)
			}
			if st := readStatus(t, w); st != (agentrun.ClaudeStatus{}) {
				t.Errorf("status = %+v, want nothing recorded", st)
			}
			if got := git(t, w.cfg.RepoDir, "log", "-1", "--format=%s"); got != "seed" {
				t.Errorf("last commit = %q", got)
			}
		})
	}
}

func TestFinishSaysWhetherTheBranchIsAhead(t *testing.T) {
	for name, tc := range map[string]struct {
		earlier, now, pushed, ahead bool
	}{
		"a new branch":                        {now: true, pushed: true},
		"no branch and no commits":            {},
		"an unchanged branch with work":       {earlier: true, ahead: true},
		"a branch with work and a new commit": {earlier: true, now: true, pushed: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := savingWorld(t)
			if tc.earlier {
				agentCommits(t, w, "a.txt", "a\n", "feat: a")
				git(t, w.cfg.RepoDir, "push", "origin", "HEAD:refs/heads/"+w.cfg.Branch)
			}
			if tc.now {
				agentCommits(t, w, "b.txt", "b\n", "feat: b")
			}
			writeResult(t, w, agentrun.Summary, "done")
			mainMoves(t, w)
			if out := finishOutcome(t, w, false); out.Pushed != tc.pushed || out.Ahead != tc.ahead {
				t.Errorf("outcome = %+v, want pushed %v and ahead %v", out, tc.pushed, tc.ahead)
			}
		})
	}
	t.Run("a branch with nothing of its own", func(t *testing.T) {
		w := savingWorld(t)
		git(t, w.cfg.RepoDir, "push", "origin", "HEAD:refs/heads/"+w.cfg.Branch)
		writeResult(t, w, agentrun.Summary, "done")
		mainMoves(t, w)
		if out := finishOutcome(t, w, false); out.Pushed || out.Ahead {
			t.Errorf("outcome = %+v, want neither pushed nor ahead", out)
		}
	})
}

func TestConfigReadsWhetherToSaveUnfinishedWork(t *testing.T) {
	env := map[string]string{"ORTHANC_REMOTE": "https://example.com/r.git", "ORTHANC_BASE": "main", "ORTHANC_BRANCH": "orthanc/7"}
	for v, want := range map[string]bool{"": false, "false": false, "true": true} {
		env["ORTHANC_SAVE_UNFINISHED"] = v
		if c, err := agent.ConfigFromEnv(func(k string) string { return env[k] }); err != nil || c.SaveUnfinished != want {
			t.Errorf("%q: SaveUnfinished = %v, %v; want %v", v, c.SaveUnfinished, err, want)
		}
	}
}

// A repository's own image can have a claude step that saves nothing.
func TestFinishPushesTheCommitsOfAnOlderClaudeStep(t *testing.T) {
	w := savingWorld(t)
	agentCommits(t, w, "a.txt", "partial\n", "feat: partial")
	w.cfg.StatusFile = filepath.Join(w.workspace, "claude-status.json")
	b, _ := json.Marshal(map[string]bool{"timedOut": true, "uncommitted": true})
	writeFile(t, w.cfg.StatusFile, string(b))
	if out := finishOutcome(t, w, false); !out.Pushed || out.Saved || !out.Uncommitted {
		t.Errorf("outcome = %+v, want the commits pushed and the changes lost", out)
	}
}
