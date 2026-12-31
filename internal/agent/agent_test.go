package agent_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agent"
	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

// gitCommand is git in dir with a clean, isolated config.
func gitCommand(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	return cmd
}

// git runs gitCommand and fails the test on error.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitCommand(dir, args...).CombinedOutput()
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
	if err := os.CopyFS(w.remote, os.DirFS(seededRemote)); err != nil {
		t.Fatal(err)
	}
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

// mainMoves plays a merge to main while the run is going.
func mainMoves(t *testing.T, w *world) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "other")
	git(t, filepath.Dir(dir), "clone", w.remote, dir)
	writeFile(t, filepath.Join(dir, "merged.txt"), "merged\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-m", "feat: merged elsewhere")
	git(t, dir, "push", "origin", "HEAD:main")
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

func TestFinishPushesAFirstBuildAfterMainMoved(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	agentCommits(t, w, "a.txt", "a\n", "feat: a")
	head := git(t, w.cfg.RepoDir, "rev-parse", "HEAD")
	writeResult(t, w, agentrun.Summary, "added a")
	mainMoves(t, w)

	out := finish(t, w)

	if out.Error != "" || !out.Pushed || out.Head != head {
		t.Fatalf("outcome = %+v, want pushed %s", out, head)
	}
	if got, ok := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); !ok || got != head {
		t.Errorf("remote branch = %q (exists %v), want %s", got, ok, head)
	}
}

func TestFinishWithNoCommitsAfterMainMovedPushesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	writeResult(t, w, agentrun.Question, "which way?")
	mainMoves(t, w)

	out := finish(t, w)

	if out.Error != "" || out.Pushed {
		t.Errorf("outcome = %+v, want no push and no error", out)
	}
	if _, ok := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); ok {
		t.Error("an empty branch was pushed")
	}
}

func TestFinishRefusesRewrittenHistoryAfterMainMoved(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	agentCommits(t, w, "a.txt", "a\n", "feat: a")
	writeResult(t, w, agentrun.Summary, "a")
	if first := finish(t, w); !first.Pushed {
		t.Fatalf("setup push failed: %+v", first)
	}
	tip, _ := remoteHas(t, w, "refs/heads/"+w.cfg.Branch)
	mainMoves(t, w)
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

func TestFinishDoesNotPushWhenTheLaneDoesNotPush(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	for name, place := range map[string]string{"in a file": "file", "in a commit message": "message", "after main moved": "moved"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.cfg.Secrets = []string{"sk-ant-oat01-SECRETVALUE"}
			if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
				t.Fatal(err)
			}
			if place == "file" || place == "moved" {
				agentCommits(t, w, "leak.txt", "token=sk-ant-oat01-SECRETVALUE\n", "feat: harmless")
			} else {
				agentCommits(t, w, "a.txt", "a\n", "feat: sk-ant-oat01-SECRETVALUE")
			}
			writeResult(t, w, agentrun.Summary, "done")
			if place == "moved" {
				mainMoves(t, w)
			}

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
	t.Parallel()
	for name, content := range map[string]string{"missing": "", "invalid": `{"kind":"essay","body":"x"}`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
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

func TestClaudeArgsOmitsAnEmptyEffort(t *testing.T) {
	t.Parallel()
	joined := strings.Join(agent.ClaudeArgs("p", "claude-opus-5-6", ""), " ")
	if strings.Contains(joined, "--effort") {
		t.Errorf("args %q have --effort", joined)
	}
}

func TestClaudeArgs(t *testing.T) {
	t.Parallel()
	args := agent.ClaudeArgs("do the thing", "claude-opus-5-6", "medium")
	joined := strings.Join(args, " ")
	for _, want := range []string{"-p", "--output-format stream-json", "--verbose", "--model claude-opus-5-6", "--effort medium", "--dangerously-skip-permissions"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args %q lack %q", joined, want)
		}
	}
	if args[len(args)-1] != "do the thing" {
		t.Errorf("prompt is not the last argument: %q", args)
	}
}

func TestClaudeArgsRaiseTheCommandOutputLimit(t *testing.T) {
	t.Parallel()
	args := agent.ClaudeArgs("do the thing", "", "")
	i := slices.Index(args, "--settings")
	if i < 0 || i+1 >= len(args) {
		t.Fatalf("args %q have no --settings value", args)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(args[i+1]), &got); err != nil {
		t.Fatalf("--settings %q is not JSON: %v", args[i+1], err)
	}
	if want := map[string]any{"bashOutputMaxChars": 80000.0}; !maps.Equal(got, want) {
		t.Errorf("settings = %v, want %v", got, want)
	}
	if args[len(args)-1] != "do the thing" {
		t.Errorf("prompt is not the last argument: %q", args)
	}
}

// fakeClaude makes w's `claude` print stdout and exit with code.
func fakeClaude(t *testing.T, w *world, stdout string, code int) {
	t.Helper()
	out := filepath.Join(w.workspace, "claude-out.txt")
	writeFile(t, out, stdout)
	claudeScript(t, w, fmt.Sprintf("cat %q\nexit %d", out, code))
}

func runClaude(t *testing.T, w *world) (stdout string, err error) {
	t.Helper()
	w.cfg.StatusFile = filepath.Join(w.workspace, "claude-status.json")
	if err := os.MkdirAll(w.cfg.RepoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	prompt := filepath.Join(w.workspace, "prompt.md")
	writeFile(t, prompt, "do it")
	var out bytes.Buffer
	err = agent.RunClaude(t.Context(), w.cfg, prompt, "", "", &out, io.Discard)
	return out.String(), err
}

func readStatus(t *testing.T, w *world) agentrun.ClaudeStatus {
	t.Helper()
	b, err := os.ReadFile(w.cfg.StatusFile)
	if err != nil {
		t.Fatalf("no status file: %v", err)
	}
	var s agentrun.ClaudeStatus
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

const limitStream = `{"type":"system","subtype":"init"}
{"type":"assistant","message":{"content":[{"type":"text","text":"working"}]}}
{"type":"result","subtype":"success","is_error":true,"result":"Claude AI usage limit reached|1798000000"}
`

func TestRunClaudeRecordsAUsageLimitAndSucceeds(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	fakeClaude(t, w, limitStream, 1)
	stdout, err := runClaude(t, w)
	if err != nil {
		t.Fatalf("RunClaude = %v, want nil so that finish runs", err)
	}
	if !strings.Contains(stdout, "usage limit reached") {
		t.Errorf("the transcript was not passed through: %q", stdout)
	}
	s := readStatus(t, w)
	if !s.UsageLimit || s.ResetsAt == nil || s.ResetsAt.Unix() != 1798000000 {
		t.Errorf("status = %+v, want a limit resetting at 1798000000", s)
	}
}

func TestRunClaudeRecordsALimitWithNoResetTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	fakeClaude(t, w, `{"type":"result","is_error":true,"result":"You've hit your limit"}`+"\n", 1)
	if _, err := runClaude(t, w); err != nil {
		t.Fatal(err)
	}
	if s := readStatus(t, w); !s.UsageLimit || s.ResetsAt != nil {
		t.Errorf("status = %+v, want a limit with no reset time", s)
	}
}

func TestRunClaudeOverwritesAStatusTheAgentLeft(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.cfg.StatusFile = filepath.Join(w.workspace, "claude-status.json")
	writeFile(t, w.cfg.StatusFile, `{"usageLimit":true}`)
	fakeClaude(t, w, `{"type":"result","subtype":"success","is_error":false,"result":"done"}`+"\n", 0)
	if _, err := runClaude(t, w); err != nil {
		t.Fatal(err)
	}
	if s := readStatus(t, w); s.UsageLimit {
		t.Errorf("status = %+v, want no limit", s)
	}
}

func TestRunClaudeOtherErrorsAreStillFailures(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	fakeClaude(t, w, `{"type":"result","is_error":true,"result":"API Error: 500"}`+"\n", 1)
	if _, err := runClaude(t, w); err == nil {
		t.Error("RunClaude = nil for a non-limit error")
	}
	if s := readStatus(t, w); s.UsageLimit {
		t.Errorf("status = %+v", s)
	}
}

func TestRunClaudeIgnoresLimitTalkInsideAnAssistantMessage(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	fakeClaude(t, w, `{"type":"assistant","message":{"content":[{"type":"text","text":"usage limit reached"}]}}
{"type":"result","is_error":false,"result":"I added a usage limit reached message"}
`, 0)
	if _, err := runClaude(t, w); err != nil {
		t.Fatal(err)
	}
	if s := readStatus(t, w); s.UsageLimit {
		t.Errorf("status = %+v, want no limit", s)
	}
}

// Without SaveUnfinished, which only a Building run has.
func TestFinishReportsAHeldRunWithoutPushing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	agentCommits(t, w, "a.txt", "partial\n", "partial work")
	writeResult(t, w, agentrun.Summary, "should be ignored")
	w.cfg.StatusFile = filepath.Join(w.workspace, "claude-status.json")
	at := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)
	b, _ := json.Marshal(agentrun.ClaudeStatus{UsageLimit: true, ResetsAt: &at})
	writeFile(t, w.cfg.StatusFile, string(b))

	var logs bytes.Buffer
	if err := agent.Finish(t.Context(), w.cfg, &logs); err != nil {
		t.Fatalf("Finish = %v, want nil (exit 0)", err)
	}
	out, err := agentrun.ParseOutcome(&logs)
	if err != nil {
		t.Fatal(err)
	}
	if !out.UsageLimit || out.ResetsAt == nil || !out.ResetsAt.Equal(at) || out.Result != nil || out.Pushed || out.Error != "" {
		t.Errorf("outcome = %+v", out)
	}
	if _, ok := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); ok {
		t.Error("a held run pushed its branch")
	}
}

const usageResult = `{"type":"result","subtype":"success","is_error":false,"result":"done","total_cost_usd":0.5,"usage":{"input_tokens":3,"output_tokens":4,"cache_read_input_tokens":5,"cache_creation_input_tokens":6}}` + "\n"

func TestRunClaudeRecordsTokensAndCostFromTheLastResult(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := `{"type":"result","is_error":false,"result":"x","total_cost_usd":9,"usage":{"input_tokens":999}}` + "\n"
	fakeClaude(t, w, first+usageResult, 0)
	if _, err := runClaude(t, w); err != nil {
		t.Fatal(err)
	}
	want := agentrun.Usage{InputTokens: 3, OutputTokens: 4, CacheReadTokens: 5, CacheCreationTokens: 6, CostUSD: 0.5}
	if s := readStatus(t, w); s.Usage == nil || *s.Usage != want {
		t.Errorf("usage = %+v, want %+v", s.Usage, want)
	}
}

func TestRunClaudeRecordsNoUsageWhenItIsMissingOrMalformed(t *testing.T) {
	t.Parallel()
	for name, stream := range map[string]string{
		"missing":   `{"type":"result","is_error":false,"result":"x"}` + "\n",
		"malformed": `{"type":"result","is_error":false,"result":"x","usage":"lots","total_cost_usd":"free"}` + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			fakeClaude(t, w, stream, 0)
			if _, err := runClaude(t, w); err != nil {
				t.Fatal(err)
			}
			if s := readStatus(t, w); s.Usage != nil {
				t.Errorf("usage = %+v, want none", s.Usage)
			}
		})
	}
}

func TestRunClaudeRecordsUsageOnAUsageLimitToo(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	fakeClaude(t, w, `{"type":"result","is_error":true,"result":"usage limit reached","usage":{"input_tokens":7}}`+"\n", 1)
	if _, err := runClaude(t, w); err != nil {
		t.Fatal(err)
	}
	if s := readStatus(t, w); !s.UsageLimit || s.Usage == nil || s.Usage.InputTokens != 7 {
		t.Errorf("status = %+v", s)
	}
}

func TestFinishCopiesUsageIntoTheOutcomeOnEveryPath(t *testing.T) {
	t.Parallel()
	want := agentrun.Usage{InputTokens: 1, OutputTokens: 2, CostUSD: 0.1}
	setStatus := func(t *testing.T, w *world, st agentrun.ClaudeStatus) {
		w.cfg.StatusFile = filepath.Join(w.workspace, "claude-status.json")
		b, _ := json.Marshal(st)
		writeFile(t, w.cfg.StatusFile, string(b))
	}
	check := func(t *testing.T, w *world, wantErr bool) {
		out := finishOutcome(t, w, wantErr)
		if out.Usage == nil || *out.Usage != want {
			t.Errorf("usage = %+v, want %+v (outcome %+v)", out.Usage, want, out)
		}
	}
	t.Run("result", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.cfg.Push = false
		writeResult(t, w, agentrun.Summary, "ok")
		setStatus(t, w, agentrun.ClaudeStatus{Usage: &want})
		check(t, w, false)
	})
	t.Run("usage limit", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		setStatus(t, w, agentrun.ClaudeStatus{UsageLimit: true, Usage: &want})
		check(t, w, false)
	})
	t.Run("error", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.cfg.Push = false
		setStatus(t, w, agentrun.ClaudeStatus{Usage: &want}) // no result file
		check(t, w, true)
	})
}

func finishOutcome(t *testing.T, w *world, wantErr bool) agentrun.Outcome {
	t.Helper()
	var logs bytes.Buffer
	if err := agent.Finish(t.Context(), w.cfg, &logs); (err != nil) != wantErr {
		t.Fatalf("Finish = %v, wantErr %v", err, wantErr)
	}
	out, err := agentrun.ParseOutcome(&logs)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

const (
	rejectedEvent = `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1797742800,"rateLimitType":"five_hour"}}`
	fiveHourLimit = `{"type":"result","subtype":"success","is_error":true,"api_error_status":429,"api_error_type":"rate_limit_error","api_error":"usage_limit_reached","result":"You've hit your 5-hour limit · resets 5am (UTC)","total_cost_usd":0}`
)

func TestRunClaudeHoldsOnTheFiveHourLimit(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	fakeClaude(t, w, rejectedEvent+"\n"+fiveHourLimit+"\n", 1)
	if _, err := runClaude(t, w); err != nil {
		t.Fatalf("RunClaude = %v, want nil", err)
	}
	if s := readStatus(t, w); !s.UsageLimit || s.ResetsAt == nil || s.ResetsAt.Unix() != 1797742800 {
		t.Errorf("status = %+v, want a limit resetting at 1797742800", s)
	}
}

func TestRunClaudeCountsAUsageLimitByItsAPIError(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	fakeClaude(t, w, `{"type":"result","is_error":true,"api_error":"usage_limit_reached","result":"Something new"}`+"\n", 1)
	if _, err := runClaude(t, w); err != nil {
		t.Fatal(err)
	}
	if s := readStatus(t, w); !s.UsageLimit || s.ResetsAt != nil {
		t.Errorf("status = %+v, want a limit with no reset time", s)
	}
}

func TestRunClaudeCountsA429RateLimitErrorAsALimit(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	fakeClaude(t, w, `{"type":"result","is_error":true,"api_error_status":429,"api_error_type":"rate_limit_error","result":"Slow down"}`+"\n", 1)
	if _, err := runClaude(t, w); err != nil {
		t.Fatal(err)
	}
	if s := readStatus(t, w); !s.UsageLimit {
		t.Errorf("status = %+v, want a limit", s)
	}
}

func TestRunClaudeIgnoresARateLimitErrorOnASuccessfulResult(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	fakeClaude(t, w, `{"type":"result","is_error":false,"api_error_status":429,"api_error_type":"rate_limit_error","api_error":"usage_limit_reached","result":"done"}`+"\n", 0)
	if _, err := runClaude(t, w); err != nil {
		t.Fatal(err)
	}
	if s := readStatus(t, w); s.UsageLimit {
		t.Errorf("status = %+v, want no limit", s)
	}
}

func TestRunClaudePrefersTheResultSuffixForTheResetTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	fakeClaude(t, w, rejectedEvent+"\n"+limitStream, 1)
	if _, err := runClaude(t, w); err != nil {
		t.Fatal(err)
	}
	if s := readStatus(t, w); s.ResetsAt == nil || s.ResetsAt.Unix() != 1798000000 {
		t.Errorf("status = %+v, want the suffix time 1798000000", s)
	}
}

func TestRunClaudeUsesTheLatestRejectedRateLimitEvent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ev := func(status string, at int) string {
		return fmt.Sprintf(`{"type":"rate_limit_event","rate_limit_info":{"status":%q,"resetsAt":%d}}`+"\n", status, at)
	}
	fakeClaude(t, w, ev("rejected", 1797000000)+ev("rejected", 1797742800)+ev("allowed", 1799000000)+fiveHourLimit+"\n", 1)
	if _, err := runClaude(t, w); err != nil {
		t.Fatal(err)
	}
	if s := readStatus(t, w); s.ResetsAt == nil || s.ResetsAt.Unix() != 1797742800 {
		t.Errorf("status = %+v, want 1797742800", s)
	}
}
