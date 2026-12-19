package agent_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agent"
	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

// git runs git in dir with a clean, isolated config and fails the test on error.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// world is a bare "GitHub" remote with one commit on main, plus a workspace.
type world struct {
	remote    string // path of the bare remote
	workspace string
	result    string
	cfg       agent.Config
}

func newWorld(t *testing.T) *world {
	t.Helper()
	root := t.TempDir()
	w := &world{remote: filepath.Join(root, "remote.git"), workspace: filepath.Join(root, "workspace")}
	git(t, root, "init", "--bare", "-b", "main", w.remote)
	seed := filepath.Join(root, "seed")
	git(t, root, "clone", w.remote, seed)
	writeFile(t, filepath.Join(seed, "README.md"), "hello\n")
	git(t, seed, "add", ".")
	git(t, seed, "commit", "-m", "seed")
	git(t, seed, "push", "origin", "HEAD:main")
	if err := os.MkdirAll(w.workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	w.result = filepath.Join(w.workspace, "result.json")
	w.cfg = agent.Config{
		Remote:     "file://" + w.remote,
		Base:       "main",
		Branch:     "orthanc/7-add-thing",
		RepoDir:    filepath.Join(w.workspace, "repo"),
		ResultFile: w.result,
		GitName:    "orthanc[bot]",
		GitEmail:   "1+orthanc[bot]@users.noreply.github.com",
		Push:       true,
		ScratchDir: filepath.Join(root, "scratch"),
	}
	return w
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeResult(t *testing.T, w *world, kind agentrun.Kind, body string) {
	t.Helper()
	b, _ := json.Marshal(agentrun.Result{Kind: kind, Body: body})
	writeFile(t, w.result, string(b))
}

// agentCommits plays the agent: it commits a file in the workspace.
func agentCommits(t *testing.T, w *world, name, content, msg string) {
	t.Helper()
	writeFile(t, filepath.Join(w.cfg.RepoDir, name), content)
	git(t, w.cfg.RepoDir, "add", ".")
	git(t, w.cfg.RepoDir, "commit", "-m", msg)
}

func remoteHas(t *testing.T, w *world, ref string) (string, bool) {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", ref)
	cmd.Dir = w.remote
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err == nil
}

func finish(t *testing.T, w *world) agentrun.Outcome {
	t.Helper()
	var logs bytes.Buffer
	_ = agent.Finish(t.Context(), w.cfg, &logs)
	out, err := agentrun.ParseOutcome(&logs)
	if err != nil {
		t.Fatalf("no outcome in finish's output: %v\n%s", err, logs.String())
	}
	return out
}

func TestPrepareStartsANewBranchFromBase(t *testing.T) {
	w := newWorld(t)

	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if got := git(t, w.cfg.RepoDir, "rev-parse", "--abbrev-ref", "HEAD"); got != w.cfg.Branch {
		t.Errorf("checked out %q, want %q", got, w.cfg.Branch)
	}
	main, _ := remoteHas(t, w, "refs/heads/main")
	if got := git(t, w.cfg.RepoDir, "rev-parse", "HEAD"); got != main {
		t.Errorf("HEAD = %s, want main's tip %s", got, main)
	}
	if got := git(t, w.cfg.RepoDir, "config", "user.name"); got != w.cfg.GitName {
		t.Errorf("user.name = %q", got)
	}
}

func TestPrepareContinuesAnExistingBranch(t *testing.T) {
	w := newWorld(t)
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	agentCommits(t, w, "a.txt", "a\n", "feat: a")
	writeResult(t, w, agentrun.Summary, "added a")
	if out := finish(t, w); !out.Pushed {
		t.Fatalf("first run did not push: %+v", out)
	}
	tip, _ := remoteHas(t, w, "refs/heads/"+w.cfg.Branch)

	if err := os.RemoveAll(w.cfg.RepoDir); err != nil {
		t.Fatal(err)
	}
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatalf("second Prepare: %v", err)
	}
	if got := git(t, w.cfg.RepoDir, "rev-parse", "HEAD"); got != tip {
		t.Errorf("HEAD = %s, want the branch tip %s", got, tip)
	}
}

func TestFinishPushesTheAgentsCommitsToItsBranch(t *testing.T) {
	w := newWorld(t)
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	agentCommits(t, w, "a.txt", "a\n", "feat: a")
	head := git(t, w.cfg.RepoDir, "rev-parse", "HEAD")
	writeResult(t, w, agentrun.Summary, "added a")

	out := finish(t, w)

	if out.Error != "" || !out.Pushed || out.Head != head {
		t.Fatalf("outcome = %+v, want pushed %s", out, head)
	}
	if out.Result == nil || out.Result.Kind != agentrun.Summary || out.Result.Body != "added a" {
		t.Errorf("result = %+v", out.Result)
	}
	if got, ok := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); !ok || got != head {
		t.Errorf("remote branch = %q (exists %v), want %s", got, ok, head)
	}
	if mainTip, _ := remoteHas(t, w, "refs/heads/main"); mainTip == head {
		t.Error("main moved")
	}
}

func TestFinishWithNoCommitsPushesNothing(t *testing.T) {
	w := newWorld(t)
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	writeResult(t, w, agentrun.Question, "which way?")

	out := finish(t, w)

	if out.Error != "" || out.Pushed {
		t.Errorf("outcome = %+v, want no push and no error", out)
	}
	if _, ok := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); ok {
		t.Error("an empty branch was pushed")
	}
}

func TestFinishDoesNotPushWhenTheLaneDoesNotPush(t *testing.T) {
	w := newWorld(t)
	w.cfg.Push = false
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	agentCommits(t, w, "a.txt", "a\n", "wip")
	writeResult(t, w, agentrun.Plan, "the plan")

	out := finish(t, w)

	if out.Error != "" || out.Pushed || out.Result == nil || out.Result.Kind != agentrun.Plan {
		t.Errorf("outcome = %+v, want the plan and no push", out)
	}
	if _, ok := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); ok {
		t.Error("a planning run pushed")
	}
}

func TestFinishIgnoresTheWorkspacesGitConfigAndHooks(t *testing.T) {
	w := newWorld(t)
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	agentCommits(t, w, "a.txt", "a\n", "feat: a")
	// A hostile agent redirects pushes and plants hooks in its own repo.
	evil := filepath.Join(t.TempDir(), "evil.git")
	git(t, w.cfg.RepoDir, "init", "--bare", evil)
	git(t, w.cfg.RepoDir, "config", "url.file://"+evil+".insteadOf", "file://"+w.remote)
	marker := filepath.Join(t.TempDir(), "hook-ran")
	hook := "#!/bin/sh\ntouch " + marker + "\n"
	for _, h := range []string{"pre-push", "post-checkout", "reference-transaction", "pre-commit"} {
		writeFile(t, filepath.Join(w.cfg.RepoDir, ".git", "hooks", h), hook)
		_ = os.Chmod(filepath.Join(w.cfg.RepoDir, ".git", "hooks", h), 0o755)
	}
	writeResult(t, w, agentrun.Summary, "added a")

	out := finish(t, w)

	if !out.Pushed {
		t.Fatalf("outcome = %+v, want a push to the real remote", out)
	}
	if _, ok := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); !ok {
		t.Error("the real remote did not get the branch")
	}
	cmd := exec.Command("git", "for-each-ref")
	cmd.Dir = evil
	if refs, _ := cmd.Output(); len(bytes.TrimSpace(refs)) > 0 {
		t.Errorf("the push was redirected: evil remote has %s", refs)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a workspace hook ran during finish")
	}
}

func TestFinishRefusesRewrittenHistory(t *testing.T) {
	w := newWorld(t)
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	agentCommits(t, w, "a.txt", "a\n", "feat: a")
	writeResult(t, w, agentrun.Summary, "a")
	first := finish(t, w)
	if !first.Pushed {
		t.Fatalf("setup push failed: %+v", first)
	}
	tip, _ := remoteHas(t, w, "refs/heads/"+w.cfg.Branch)
	git(t, w.cfg.RepoDir, "reset", "--hard", "HEAD~1")
	agentCommits(t, w, "b.txt", "b\n", "feat: b instead")

	out := finish(t, w)

	if out.Pushed || !strings.Contains(out.Error, "rewrite") {
		t.Errorf("outcome = %+v, want a refused history rewrite", out)
	}
	if got, _ := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); got != tip {
		t.Error("the branch was overwritten")
	}
}

func TestFinishRefusesToPushASecret(t *testing.T) {
	for name, place := range map[string]string{"in a file": "file", "in a commit message": "message"} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.cfg.Secrets = []string{"sk-ant-oat01-SECRETVALUE"}
			if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
				t.Fatal(err)
			}
			if place == "file" {
				agentCommits(t, w, "leak.txt", "token=sk-ant-oat01-SECRETVALUE\n", "feat: harmless")
			} else {
				agentCommits(t, w, "a.txt", "a\n", "feat: sk-ant-oat01-SECRETVALUE")
			}
			writeResult(t, w, agentrun.Summary, "done")

			out := finish(t, w)

			if out.Pushed || !strings.Contains(out.Error, "secret") {
				t.Errorf("outcome = %+v, want a refused push", out)
			}
			if strings.Contains(out.Error, "SECRETVALUE") {
				t.Error("the error repeats the secret")
			}
			if _, ok := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); ok {
				t.Error("the secret was pushed")
			}
		})
	}
}

func TestFinishReportsAMissingOrInvalidResult(t *testing.T) {
	for name, content := range map[string]string{"missing": "", "invalid": `{"kind":"essay","body":"x"}`} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
				t.Fatal(err)
			}
			if content != "" {
				writeFile(t, w.result, content)
			}
			out := finish(t, w)
			if out.Error == "" || out.Result != nil {
				t.Errorf("outcome = %+v, want an error and no result", out)
			}
		})
	}
}

func TestClaudeArgs(t *testing.T) {
	args := agent.ClaudeArgs("do the thing", "claude-sonnet-5-5")
	joined := strings.Join(args, " ")
	for _, want := range []string{"-p", "--output-format stream-json", "--verbose", "--model claude-sonnet-5-5", "--dangerously-skip-permissions"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args %q lack %q", joined, want)
		}
	}
	if args[len(args)-1] != "do the thing" {
		t.Errorf("prompt is not the last argument: %q", args)
	}
}
