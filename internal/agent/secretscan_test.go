package agent_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agent"
	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

// credWorld is a prepared workspace for a run that holds both credentials and
// has written its result.
func credWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.cfg.Secrets = []string{claudeCred}
	w.cfg.TokenFile = filepath.Join(t.TempDir(), "token")
	writeFile(t, w.cfg.TokenFile, pushCred+"\n")
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	writeResult(t, w, agentrun.Summary, "done")
	return w
}

// wantSecretRefused checks that finish refuses the push for a secret, leaves
// every ref on the remote alone, and prints and returns none of hidden.
func wantSecretRefused(t *testing.T, w *world, hidden ...string) {
	t.Helper()
	before := git(t, w.remote, "for-each-ref")
	var logs bytes.Buffer

	err := agent.Finish(t.Context(), w.cfg, &logs)

	if after := git(t, w.remote, "for-each-ref"); after != before {
		t.Errorf("the remote's refs changed from\n%s\nto\n%s", before, after)
	}
	if err == nil || !strings.Contains(err.Error(), "refusing to push: the commits contain a secret") {
		t.Fatalf("Finish = %v, want a push refused for a secret", err)
	}
	out, parseErr := agentrun.ParseOutcome(strings.NewReader(logs.String()))
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	if out.Pushed || out.Error != err.Error() {
		t.Errorf("outcome = %+v, want no push and the error %q", out, err)
	}
	all := logs.String() + err.Error()
	for _, s := range append(hidden, "SECRETVALUE", "PUSHTOKEN", claudeCredB64[:20], pushCredB64[:20]) {
		if strings.Contains(all, s) {
			t.Errorf("finish's output holds %q: %s", s, all)
		}
	}
}

// credForms are the spellings of a credential that a push must not hold.
var credForms = map[string]string{
	"the Claude token":                           claudeCred,
	"the Claude token in base64":                 claudeCredB64,
	"the Claude token in base64 without padding": strings.TrimRight(claudeCredB64, "="),
	"the push token":                             pushCred,
	"the push token in base64":                   pushCredB64,
}

func TestFinishRefusesACredentialInABinaryFile(t *testing.T) {
	t.Parallel()
	for name, form := range credForms {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := credWorld(t)
			agentCommits(t, w, "data.bin", "\x00\x01"+form+"\x00", "feat: add data")
			wantSecretRefused(t, w)
		})
	}
}

// mergesMain plays the agent merging the base branch's current tip. Files in
// extra are changed in the merge commit itself, so neither parent has them.
func mergesMain(t *testing.T, w *world, extra map[string]string) {
	t.Helper()
	git(t, w.cfg.RepoDir, "fetch", "origin", "main")
	git(t, w.cfg.RepoDir, "merge", "--no-ff", "--no-commit", "FETCH_HEAD")
	for name, content := range extra {
		writeFile(t, filepath.Join(w.cfg.RepoDir, name), content)
	}
	git(t, w.cfg.RepoDir, "add", ".")
	git(t, w.cfg.RepoDir, "commit", "-m", "chore: merge main")
}

func TestFinishRefusesACredentialAddedInAMergeCommit(t *testing.T) {
	t.Parallel()
	for name, form := range credForms {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := credWorld(t)
			agentCommits(t, w, "a.txt", "a\n", "feat: a")
			mainMoves(t, w)
			mergesMain(t, w, map[string]string{"leak.txt": "it is " + form + "\n"})
			wantSecretRefused(t, w)
		})
	}
}

func TestFinishRefusesACredentialALaterCommitDeletes(t *testing.T) {
	t.Parallel()
	w := credWorld(t)
	agentCommits(t, w, "data.bin", "\x00"+claudeCred, "feat: add data")
	git(t, w.cfg.RepoDir, "rm", "data.bin")
	git(t, w.cfg.RepoDir, "commit", "-m", "fix: remove data")
	wantSecretRefused(t, w)
}

func TestFinishRefusesACredentialInTheAuthorName(t *testing.T) {
	t.Parallel()
	w := credWorld(t)
	writeFile(t, filepath.Join(w.cfg.RepoDir, "a.txt"), "a\n")
	git(t, w.cfg.RepoDir, "add", ".")
	git(t, w.cfg.RepoDir, "commit", "-m", "feat: a", "--author", pushCred+" <a@example.com>")
	wantSecretRefused(t, w)
}

func TestFinishLeavesAnExistingBranchAloneWhenItRefusesACredential(t *testing.T) {
	t.Parallel()
	w := credWorld(t)
	agentCommits(t, w, "a.txt", "a\n", "feat: a")
	git(t, w.cfg.RepoDir, "push", "origin", "HEAD:refs/heads/"+w.cfg.Branch)
	agentCommits(t, w, "data.bin", "\x00"+claudeCred, "feat: add data")
	wantSecretRefused(t, w)
}

// A tree object holds one path segment, so no single object holds this
// credential. The file's content is already on the remote.
func TestFinishRefusesACredentialSplitAcrossAPath(t *testing.T) {
	t.Parallel()
	const (
		cred = "sk-ant-oat01-SECRETVA???LUE"
		b64  = "c2stYW50LW9hdDAxLVNFQ1JFVFZBPz8/TFVF"
	)
	commit := map[string]func(*testing.T, *world){
		"in an ordinary commit": func(t *testing.T, w *world) {
			agentCommits(t, w, b64, "hello\n", "docs: harmless")
		},
		"in a merge commit": func(t *testing.T, w *world) {
			agentCommits(t, w, "a.txt", "a\n", "feat: a")
			mainMoves(t, w)
			mergesMain(t, w, map[string]string{b64: "hello\n"})
		},
	}
	for name, commits := range commit {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := credWorld(t)
			w.cfg.Secrets = []string{cred}
			commits(t, w)
			wantSecretRefused(t, w, b64[:20])
		})
	}
}

// The value is already public, so refusing would only block the clean-up.
func TestFinishPushesACommitThatRemovesAPublishedCredential(t *testing.T) {
	t.Parallel()
	w := credWorld(t)
	agentCommits(t, w, "leak.txt", claudeCred+"\n", "feat: oops")
	git(t, w.cfg.RepoDir, "push", "origin", "HEAD:refs/heads/"+w.cfg.Branch)
	git(t, w.cfg.RepoDir, "rm", "leak.txt")
	git(t, w.cfg.RepoDir, "commit", "-m", "fix: remove the credential")
	wantPushed(t, w)
}

// The edit republishes the whole file, with the credential still in it.
func TestFinishRefusesAnEditThatLeavesAPublishedCredentialInTheFile(t *testing.T) {
	t.Parallel()
	w := credWorld(t)
	lines := strings.Repeat("line\n", 50)
	agentCommits(t, w, "leak.txt", claudeCred+"\n"+lines, "feat: oops")
	git(t, w.cfg.RepoDir, "push", "origin", "HEAD:refs/heads/"+w.cfg.Branch)
	agentCommits(t, w, "leak.txt", claudeCred+"\n"+lines+"more\n", "feat: more")
	wantSecretRefused(t, w)
}

func TestFinishPushesAnOrdinaryBinaryFile(t *testing.T) {
	t.Parallel()
	const content = "\x7fELF\x00\x01\xff\xfe\x00end"
	w := credWorld(t)
	agentCommits(t, w, "data.bin", content, "feat: add data")
	wantPushed(t, w)
	if got := git(t, w.remote, "cat-file", "blob", w.cfg.Branch+":data.bin"); got != content {
		t.Errorf("the remote's data.bin = %q, want %q", got, content)
	}
}

func TestFinishPushesAnOrdinaryMergeOfMain(t *testing.T) {
	t.Parallel()
	w := credWorld(t)
	agentCommits(t, w, "a.txt", "a\n", "feat: a")
	first := git(t, w.cfg.RepoDir, "rev-parse", "HEAD")
	mainMoves(t, w)
	mergesMain(t, w, nil)
	wantPushed(t, w)
	want := first + " " + git(t, w.remote, "rev-parse", "main")
	if got := git(t, w.remote, "log", "-1", "--format=%P", w.cfg.Branch); got != want {
		t.Errorf("the pushed merge's parents = %q, want %q", got, want)
	}
}
