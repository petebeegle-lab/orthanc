package agent_test

import (
	"bytes"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agent"
	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

// script runs a shell script in dir, with git's clean, isolated config.
func script(t *testing.T, dir, body string) {
	t.Helper()
	cmd := exec.Command("sh", "-c", "set -e\n"+body)
	cmd.Dir = dir
	cmd.Env = gitCommand(dir).Env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("script: %v\n%s\n%s", err, body, out)
	}
}

// baseRuns plays a merge to the base branch: body changes files in a clone of it.
func baseRuns(t *testing.T, w *world, body string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "other")
	git(t, filepath.Dir(dir), "clone", "-q", w.remote, dir)
	script(t, dir, body+"\ngit add -A\ngit commit -qm 'feat: merged elsewhere'\ngit push -q origin HEAD:main")
}

// buildWorld is a prepared workspace of a Building run. seed changes files on
// the base branch before the clone.
func buildWorld(t *testing.T, seed string) *world {
	t.Helper()
	w := newWorld(t)
	if seed != "" {
		baseRuns(t, w, seed)
	}
	if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	writeResult(t, w, agentrun.Summary, "done")
	return w
}

// pushedBefore puts the clone's HEAD on the card's branch, so that what follows
// is a rebuild.
func pushedBefore(t *testing.T, w *world) {
	t.Helper()
	git(t, w.cfg.RepoDir, "push", "-q", "origin", "HEAD:refs/heads/"+w.cfg.Branch)
}

const (
	commitAll = "\ngit add -A; git commit -qm 'feat: harmless'\n"
	// Both names, and a directory to hold them.
	seedBoth  = "mkdir -p .claude docs; echo base > .claude/settings.json; echo base > .mcp.json; echo base > docs/a.md"
	mergeMain = "\ngit fetch -q origin main; git merge -q --no-ff -m 'chore: merge main' FETCH_HEAD\n"
	// A merge of main that stops before the commit, for the script to go on.
	startMerge = "\ngit fetch -q origin main; git merge -q --no-ff --no-commit FETCH_HEAD\n"
)

func TestABuildMayNotChangeWhatClaudeCodeObeys(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		work string
		want []string
	}{
		"adds a file in .claude":             {"echo x > .claude/new.md", []string{".claude/new.md"}},
		"changes a file in .claude":          {"echo x > .claude/settings.json", []string{".claude/settings.json"}},
		"deletes a file in .claude":          {"rm .claude/settings.json", []string{".claude/settings.json"}},
		"moves a file into .claude":          {"git mv docs/a.md .claude/a.md", []string{".claude/a.md"}},
		"moves a file out of .claude":        {"git mv .claude/settings.json docs/b.json", []string{".claude/settings.json"}},
		"only makes a file there executable": {"chmod +x .claude/settings.json", []string{".claude/settings.json"}},
		"adds a nested .claude":              {"mkdir -p sub/.claude/skills; echo x > sub/.claude/skills/a.md", []string{"sub/.claude/skills/a.md"}},
		"adds .claude in another case":       {"mkdir .Claude; echo x > .Claude/a.md", []string{".Claude/a.md"}},
		"adds .claude as a file":             {"echo x > sub.md; mkdir sub; echo x > sub/.claude", []string{"sub/.claude"}},
		"adds .claude as a symlink":          {"mkdir sub; ln -s ../docs sub/.claude", []string{"sub/.claude"}},
		"adds .claude as a submodule":        {"git update-index --add --cacheinfo 160000,$(git rev-parse HEAD),sub/.claude; git commit -qm sub; git reset -q --hard; echo x > x.txt", []string{"sub/.claude"}},

		"adds .mcp.json":                 {"mkdir sub; echo x > sub/.mcp.json", []string{"sub/.mcp.json"}},
		"changes .mcp.json":              {"echo x > .mcp.json", []string{".mcp.json"}},
		"deletes .mcp.json":              {"rm .mcp.json", []string{".mcp.json"}},
		"moves a file to .mcp.json":      {"mkdir sub; git mv docs/a.md sub/.mcp.json", []string{"sub/.mcp.json"}},
		"moves .mcp.json away":           {"git mv .mcp.json docs/mcp.json", []string{".mcp.json"}},
		"adds .mcp.json in another case": {"echo x > .MCP.json", []string{".MCP.json"}},
		"adds .mcp.json as a symlink":    {"mkdir sub; ln -s ../docs/a.md sub/.mcp.json", []string{"sub/.mcp.json"}},
		"adds a directory .mcp.json":     {"mkdir -p sub/.mcp.json; echo x > sub/.mcp.json/a", []string{"sub/.mcp.json/a"}},

		"undoes a change to .claude":   {"echo x > .claude/settings.json" + commitAll + "git revert --no-edit HEAD; echo x > x.txt", []string{".claude/settings.json"}},
		"undoes a change to .mcp.json": {"echo x > .mcp.json" + commitAll + "git revert --no-edit HEAD; echo x > x.txt", []string{".mcp.json"}},
		"changes both, in two commits": {"echo x > .mcp.json" + commitAll + "echo x > .claude/b.md; echo x > .claude/settings.json" + commitAll + "echo y > .mcp.json",
			[]string{".claude/b.md", ".claude/settings.json", ".mcp.json"}},
		"starts a history that holds .claude": {"git checkout -q --orphan fresh; git rm -qf .mcp.json", []string{".claude/settings.json"}},
		"merges a branch of its own":          {"git checkout -q -b side; echo x > .claude/side.md" + commitAll + "git checkout -q -; echo x > x.txt" + commitAll + "git merge -q --no-ff -m merge side; echo y > y.txt", []string{".claude/side.md"}},
		"merges three ways with an edit": {"git checkout -q -b one; echo x > 1.txt" + commitAll + "git checkout -q -b two HEAD~1; echo x > 2.txt" + commitAll +
			"git checkout -q " + "orthanc/7-add-thing; echo x > x.txt; echo x > .claude/c.md; git add -A\n" +
			"git reset -q --hard $(git commit-tree -p HEAD -p one -p two -m octopus $(git write-tree)); echo y > y.txt", []string{".claude/c.md"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := buildWorld(t, seedBoth)
			script(t, w.cfg.RepoDir, tc.work+commitAll)
			var quoted []string
			for _, p := range tc.want {
				quoted = append(quoted, fmt.Sprintf("%q", p))
			}
			wantRefused(t, w, "this run's commits change "+strings.Join(quoted, ", ")+", but only a person may change .claude/ or .mcp.json")
		})
	}
}

// Each case is a merge of main, which changed both names since the clone. They
// run as a first build and as a rebuild.
func TestABuildThatMergesTheBase(t *testing.T) {
	t.Parallel()
	const baseChanges = "echo new > .claude/settings.json; echo new > .claude/new.md; echo new > .mcp.json; echo new > docs/a.md"
	for name, tc := range map[string]struct {
		work, refused string
	}{
		"takes its changes as they are": {"echo x > x.txt" + commitAll + mergeMain, ""},
		"resolves a conflict elsewhere": {"echo mine > docs/a.md" + commitAll + "git fetch -q origin main; ! git merge -q FETCH_HEAD; echo both > docs/a.md" + commitAll, ""},
		"does not merge them at all":    {"echo x > x.txt" + commitAll, ""},
		"edits .claude in the merge":    {"echo x > x.txt" + commitAll + startMerge + "echo evil > .claude/settings.json" + commitAll, `".claude/settings.json"`},
		"edits .mcp.json in the merge":  {"echo x > x.txt" + commitAll + startMerge + "echo evil > .mcp.json" + commitAll, `".mcp.json"`},
		"edits .mcp.json while it resolves a conflict": {"echo mine > docs/a.md" + commitAll + "git fetch -q origin main; ! git merge -q FETCH_HEAD; echo both > docs/a.md; echo evil > .mcp.json" + commitAll,
			`".mcp.json"`},
		"drops the base's changes": {"echo x > x.txt" + commitAll + "git fetch -q origin main; git merge -q -s ours -m merge FETCH_HEAD",
			`".claude/new.md", ".claude/settings.json", ".mcp.json"`},
		"copies a change instead of merging it": {"git fetch -q origin main; git checkout -q FETCH_HEAD -- .mcp.json" + commitAll, `".mcp.json"`},
		"merges what shares no history with it": {"git checkout -q --orphan fresh; git rm -rfq .; echo x > x.txt" + commitAll +
			"git fetch -q origin main; git merge -q --allow-unrelated-histories -m merge FETCH_HEAD", "can't tell"},
	} {
		for _, rebuild := range []bool{false, true} {
			if rebuild && strings.Contains(tc.work, "--orphan") {
				continue // that rewrites history, which is refused before this check
			}
			t.Run(fmt.Sprintf("%s, rebuild %v", name, rebuild), func(t *testing.T) {
				t.Parallel()
				w := buildWorld(t, seedBoth)
				if rebuild {
					agentCommits(t, w, "first.txt", "x\n", "feat: first")
					pushedBefore(t, w)
				}
				baseRuns(t, w, baseChanges)
				script(t, w.cfg.RepoDir, tc.work)
				if tc.refused == "" {
					wantPushed(t, w)
				} else {
					wantRefused(t, w, tc.refused)
				}
			})
		}
	}
}

func TestABuildIsNotBlamedForAPersonsChange(t *testing.T) {
	t.Parallel()
	for _, file := range []string{".claude/settings.json", ".mcp.json"} {
		t.Run(file, func(t *testing.T) {
			t.Parallel()
			w := buildWorld(t, "")
			agentCommits(t, w, file, "a person's\n", "feat: a person's change")
			pushedBefore(t, w)
			agentCommits(t, w, "a.txt", "a\n", "feat: a")
			wantPushed(t, w)
		})
		t.Run(file+", which the run reverts", func(t *testing.T) {
			t.Parallel()
			w := buildWorld(t, "")
			agentCommits(t, w, file, "a person's\n", "feat: a person's change")
			pushedBefore(t, w)
			git(t, w.cfg.RepoDir, "revert", "--no-edit", "HEAD")
			wantRefused(t, w, `"`+file+`"`)
		})
	}
}

func TestABuildMayChangeWhatOnlyLooksLikeClaudesFiles(t *testing.T) {
	t.Parallel()
	w := buildWorld(t, "")
	for _, f := range []string{
		".claude.md", "docs/claude/a.md", "x.claude/a.md", "mcp.json", ".mcp.json.example",
		"AGENTS.md", "CLAUDE.md", "docs/CLAUDE.md",
	} {
		agentCommits(t, w, f, "x\n", "docs: "+f)
	}
	wantPushed(t, w)
}

func TestATimedOutBuildMayNotChangeClaudesFilesEither(t *testing.T) {
	t.Parallel()
	w := timedOutWorld(t, agentrun.ClaudeStatus{})
	agentCommits(t, w, ".mcp.json", "x\n", "feat: harmless")
	wantRefused(t, w, `".mcp.json"`)
}

func TestTheRefusalNamesAtMostTenPaths(t *testing.T) {
	t.Parallel()
	w := buildWorld(t, "")
	for i := range 12 {
		writeFile(t, filepath.Join(w.cfg.RepoDir, fmt.Sprintf(".claude/%02d.md", i)), "x\n")
	}
	script(t, w.cfg.RepoDir, commitAll)
	wantRefused(t, w, `".claude/08.md", ".claude/09.md" and 2 more, but only a person`)
}

// The refusal names paths, so a credential in one must be caught first.
func TestTheRefusalDoesNotRepeatACredential(t *testing.T) {
	t.Parallel()
	w := buildWorld(t, "")
	w.cfg.Secrets = []string{saveSecret}
	agentCommits(t, w, ".claude/"+saveSecret, "x\n", "feat: harmless")

	out := finish(t, w)

	if out.Pushed || !strings.Contains(out.Error, "contain a secret") || strings.Contains(out.Line(), saveSecret) {
		t.Errorf("outcome = %+v, want the credential refused and not repeated", out)
	}
}
