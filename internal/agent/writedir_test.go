package agent_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agent"
	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

// writeDirWorld is a prepared workspace for a run that may change only dir.
// The base branch already holds the seeded files.
func writeDirWorld(t *testing.T, dir string, seeded ...string) *world {
	t.Helper()
	w := newWorld(t)
	w.cfg.WriteDir = dir
	if len(seeded) > 0 {
		baseGains(t, w, seeded...)
	}
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	writeResult(t, w, agentrun.Summary, "done")
	return w
}

// baseGains plays a merge to the base branch that adds files.
func baseGains(t *testing.T, w *world, files ...string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "other")
	git(t, filepath.Dir(dir), "clone", w.remote, dir)
	for _, f := range files {
		writeFile(t, filepath.Join(dir, f), "from the base: "+f+"\n")
	}
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-m", "feat: merged elsewhere")
	git(t, dir, "push", "origin", "HEAD:main")
}

func wantPushed(t *testing.T, w *world) {
	t.Helper()
	head := git(t, w.cfg.RepoDir, "rev-parse", "HEAD")
	if out := finish(t, w); out.Error != "" || !out.Pushed || out.Head != head {
		t.Errorf("outcome = %+v, want pushed %s", out, head)
	}
	if got, _ := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); got != head {
		t.Errorf("remote branch = %q, want %s", got, head)
	}
}

// wantRefused checks that finish pushes nothing and its error holds reason.
func wantRefused(t *testing.T, w *world, reason string) {
	t.Helper()
	before, _ := remoteHas(t, w, "refs/heads/"+w.cfg.Branch)
	out := finish(t, w)
	if out.Pushed || !strings.Contains(out.Error, "refusing to push") || !strings.Contains(out.Error, reason) {
		t.Errorf("outcome = %+v, want a refused push that says %q", out, reason)
	}
	if after, _ := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); after != before {
		t.Errorf("remote branch moved from %q to %q", before, after)
	}
}

func TestFinishPushesChangesARunMayMake(t *testing.T) {
	t.Parallel()
	for dir, files := range map[string][]string{
		"notes":       {"notes/a.md", "notes/deep/b.txt", "notes/skills/c.md", "README.md", "new.md"},
		"notes/retro": {"notes/retro/a.md"},
	} {
		t.Run(dir, func(t *testing.T) {
			t.Parallel()
			w := writeDirWorld(t, dir)
			for _, f := range files {
				agentCommits(t, w, f, "x\n", "docs: "+f)
			}
			wantPushed(t, w)
		})
	}
}

func TestFinishRefusesPathsARunMayNotChange(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ dir, path string }{
		"another directory":                 {"notes", "cmd/main.go"},
		"a sibling with the same prefix":    {"notes", "notes-evil/a.md"},
		"the directory in another case":     {"notes", "Notes/a.md"},
		"the parent of a nested directory":  {"notes/retro", "notes/a.md"},
		"a file where the directory was":    {"notes", "notes"},
		"a root file that is not Markdown":  {"notes", "Makefile"},
		"AGENTS.md at the root":             {"notes", "AGENTS.md"},
		"AGENTS.md in the directory":        {"notes", "notes/deep/AGENTS.md"},
		"AGENTS.md in another case":         {"notes", "notes/agents.MD"},
		"CLAUDE.md at the root":             {"notes", "CLAUDE.md"},
		"CLAUDE.md in another case":         {"notes", "notes/Claude.md"},
		"CLAUDE.local.md":                   {"notes", "notes/CLAUDE.local.md"},
		"CLAUDE.local.md in another case":   {"notes", "claude.LOCAL.md"},
		".claude at the root":               {"notes", ".claude/settings.json"},
		".claude in the directory":          {"notes", "notes/deep/.claude/skills/x.md"},
		".claude in another case":           {"notes", "notes/.Claude/a.md"},
		".claude as a file":                 {"notes", "notes/.claude"},
		".claude as the directory":          {".claude", ".claude/a.md"},
		"skills":                            {"notes", "skills/x/SKILL.md"},
		"skills as the directory":           {"skills", "skills/x/SKILL.md"},
		"skills as the directory, any case": {"Skills", "Skills/x/SKILL.md"},
		"a directory inside skills":         {"skills/notes", "skills/notes/a.md"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := writeDirWorld(t, tc.dir)
			agentCommits(t, w, tc.path, "x\n", "docs: harmless")
			wantRefused(t, w, `"`+tc.path+`"`)
		})
	}
}

func TestFinishRefusesKindsOfChangeARunMayNotMake(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		seeded []string
		change func(t *testing.T, w *world, repo string)
		reason string
	}{
		"a symlink": {nil, func(t *testing.T, _ *world, repo string) {
			writeFile(t, filepath.Join(repo, "notes/a.md"), "x\n")
			if err := os.Symlink("../skills", filepath.Join(repo, "notes/link.md")); err != nil {
				t.Fatal(err)
			}
			git(t, repo, "add", ".")
			git(t, repo, "commit", "-m", "docs: link")
		}, `"notes/link.md"`},
		"a submodule": {nil, func(t *testing.T, _ *world, repo string) {
			git(t, repo, "update-index", "--add", "--cacheinfo", "160000,"+git(t, repo, "rev-parse", "HEAD")+",notes/sub")
			git(t, repo, "commit", "-m", "docs: sub")
		}, `"notes/sub"`},
		"a merge commit": {nil, func(t *testing.T, w *world, repo string) {
			agentCommits(t, w, "notes/a.md", "a\n", "docs: a")
			git(t, repo, "checkout", "-q", "-b", "side", "HEAD~1")
			agentCommits(t, w, "notes/b.md", "b\n", "docs: b")
			git(t, repo, "checkout", "-q", w.cfg.Branch)
			git(t, repo, "merge", "--no-ff", "-m", "merge", "side")
		}, "merge"},
		"a commit with no parent": {nil, func(t *testing.T, w *world, repo string) {
			git(t, repo, "checkout", "-q", "--orphan", "fresh")
			git(t, repo, "rm", "-rfq", ".")
			agentCommits(t, w, "notes/a.md", "a\n", "docs: a")
		}, "no parent"},
		"a rename out of skills": {[]string{"skills/x/SKILL.md"}, func(t *testing.T, _ *world, repo string) {
			if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o755); err != nil {
				t.Fatal(err)
			}
			git(t, repo, "mv", "skills/x/SKILL.md", "notes/x.md")
			git(t, repo, "commit", "-m", "docs: move")
		}, `"skills/x/SKILL.md"`},
		"a deleted AGENTS.md": {[]string{"AGENTS.md"}, func(t *testing.T, _ *world, repo string) {
			git(t, repo, "rm", "-q", "AGENTS.md")
			git(t, repo, "commit", "-m", "docs: remove")
		}, `"AGENTS.md"`},
		"a change a later commit undoes": {nil, func(t *testing.T, w *world, repo string) {
			agentCommits(t, w, "skills/x/SKILL.md", "x\n", "docs: x")
			git(t, repo, "revert", "--no-edit", "HEAD")
			agentCommits(t, w, "notes/a.md", "a\n", "docs: a")
		}, `"skills/x/SKILL.md"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := writeDirWorld(t, "notes", tc.seeded...)
			tc.change(t, w, w.cfg.RepoDir)
			wantRefused(t, w, tc.reason)
		})
	}
}

// A symlink that was already there is not a regular file either, so a run may
// not turn it into one.
func TestFinishRefusesToReplaceASymlink(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.cfg.WriteDir = "notes"
	seed := filepath.Join(t.TempDir(), "seed")
	git(t, filepath.Dir(seed), "clone", w.remote, seed)
	if err := os.Symlink("README.md", filepath.Join(seed, "link.md")); err != nil {
		t.Fatal(err)
	}
	git(t, seed, "add", ".")
	git(t, seed, "commit", "-m", "feat: link")
	git(t, seed, "push", "origin", "HEAD:main")
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	writeResult(t, w, agentrun.Summary, "done")
	if err := os.Remove(filepath.Join(w.cfg.RepoDir, "link.md")); err != nil {
		t.Fatal(err)
	}
	agentCommits(t, w, "link.md", "x\n", "docs: link")

	wantRefused(t, w, `"link.md"`)
}

func TestFinishChecksOnlyTheRunsOwnCommits(t *testing.T) {
	t.Parallel()
	t.Run("the base gained AGENTS.md during the run", func(t *testing.T) {
		t.Parallel()
		w := writeDirWorld(t, "notes")
		agentCommits(t, w, "notes/a.md", "a\n", "docs: a")
		baseGains(t, w, "AGENTS.md", "skills/x/SKILL.md")
		wantPushed(t, w)
	})
	t.Run("a person had changed AGENTS.md on the branch", func(t *testing.T) {
		t.Parallel()
		w := writeDirWorld(t, "notes")
		agentCommits(t, w, "AGENTS.md", "a person's\n", "docs: a person's change")
		git(t, w.cfg.RepoDir, "push", "origin", "HEAD:refs/heads/"+w.cfg.Branch)
		agentCommits(t, w, "notes/a.md", "a\n", "docs: a")
		wantPushed(t, w)
	})
	t.Run("a rebuild that changes AGENTS.md itself", func(t *testing.T) {
		t.Parallel()
		w := writeDirWorld(t, "notes")
		agentCommits(t, w, "notes/a.md", "a\n", "docs: a")
		git(t, w.cfg.RepoDir, "push", "origin", "HEAD:refs/heads/"+w.cfg.Branch)
		agentCommits(t, w, "AGENTS.md", "x\n", "docs: harmless")
		wantRefused(t, w, `"AGENTS.md"`)
	})
}

func TestFinishChecksWhereATimedOutRunWrote(t *testing.T) {
	t.Parallel()
	w := timedOutWorld(t, agentrun.ClaudeStatus{})
	w.cfg.WriteDir = "notes"
	agentCommits(t, w, "skills/x/SKILL.md", "x\n", "docs: x")

	wantRefused(t, w, `"skills/x/SKILL.md"`)
}

// The path error names a path, so a credential in one must be caught first.
func TestFinishDoesNotNameAPathThatHoldsACredential(t *testing.T) {
	t.Parallel()
	w := writeDirWorld(t, "notes")
	w.cfg.Secrets = []string{"sk-ant-oat01-SECRETVALUE"}
	agentCommits(t, w, "cmd/sk-ant-oat01-SECRETVALUE", "x\n", "docs: harmless")

	var logs bytes.Buffer
	err := agent.Finish(t.Context(), w.cfg, &logs)

	if err == nil || strings.Contains(logs.String()+err.Error(), "SECRETVALUE") {
		t.Errorf("Finish = %v, output %s; want a refusal that does not repeat the credential", err, logs.String())
	}
}

func TestFinishWithNoWriteDirAllowsOtherPathsAndMerges(t *testing.T) {
	t.Parallel()
	w := writeDirWorld(t, "")
	agentCommits(t, w, "AGENTS.md", "x\n", "docs: a")
	git(t, w.cfg.RepoDir, "checkout", "-q", "-b", "side", "HEAD~1")
	agentCommits(t, w, "skills/x/SKILL.md", "x\n", "docs: b")
	git(t, w.cfg.RepoDir, "checkout", "-q", w.cfg.Branch)
	git(t, w.cfg.RepoDir, "merge", "--no-ff", "-m", "merge", "side")

	wantPushed(t, w)
}

func TestConfigReadsTheWriteDir(t *testing.T) {
	t.Parallel()
	config := func(dir string) (agent.Config, error) {
		env := map[string]string{
			"ORTHANC_REMOTE": "https://example.com/r.git", "ORTHANC_BASE": "main", "ORTHANC_BRANCH": "orthanc/7",
			"ORTHANC_WRITE_DIR": dir,
		}
		return agent.ConfigFromEnv(func(k string) string { return env[k] })
	}
	for _, dir := range []string{"", "notes", "notes/retro"} {
		if c, err := config(dir); err != nil || c.WriteDir != dir {
			t.Errorf("%q: WriteDir = %q, %v", dir, c.WriteDir, err)
		}
	}
	for _, dir := range []string{"/", "/x", ".", "..", "../x", "a/../b", "./a", "a/", "a//b", "a\xff"} {
		if _, err := config(dir); err == nil || !strings.Contains(err.Error(), "ORTHANC_WRITE_DIR") {
			t.Errorf("%q: err = %v, want the bad variable named", dir, err)
		}
	}
}
