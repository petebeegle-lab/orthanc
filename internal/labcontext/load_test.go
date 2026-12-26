package labcontext_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/labcontext"
)

type fakeSource struct {
	sha     string
	tree    []gh.TreeEntry
	files   map[string]string
	treeErr error
	trees   int
	fetches int
}

func (f *fakeSource) DefaultBranch(context.Context, string) (string, error) { return "main", nil }
func (f *fakeSource) HeadSHA(context.Context, string, string) (string, error) {
	return f.sha, nil
}
func (f *fakeSource) Tree(context.Context, string, string) ([]gh.TreeEntry, error) {
	f.trees++
	return f.tree, f.treeErr
}
func (f *fakeSource) FileAt(_ context.Context, _, _, path string) ([]byte, bool, error) {
	f.fetches++
	s, ok := f.files[path]
	return []byte(s), ok, nil
}

func blob(path string, size int64) gh.TreeEntry {
	return gh.TreeEntry{Path: path, Mode: "100644", Type: "blob", Size: size}
}

func newSource() *fakeSource {
	return &fakeSource{
		sha: "s1",
		tree: []gh.TreeEntry{
			blob("AGENTS.md", 3), blob("notes.txt", 3), blob("README.md", 3),
			{Path: "orthanc", Mode: "040000", Type: "tree"},
			blob("orthanc/x.md", 3), blob("Sandbox/y.md", 3),
			blob("skills/a/SKILL.md", 3),
			{Path: "skills/a/run.sh", Mode: "100755", Type: "blob", Size: 3},
			{Path: "skills/a/link", Mode: "120000", Type: "blob", Size: 3},
			{Path: "skills/sub", Mode: "160000", Type: "commit"},
		},
		files: map[string]string{
			"AGENTS.md": "aaa", "README.md": "rrr", "orthanc/x.md": "xxx", "Sandbox/y.md": "yyy",
			"skills/a/SKILL.md": "sss", "skills/a/run.sh": "#!x",
		},
	}
}

func paths(l labcontext.Loaded) []string {
	var out []string
	for _, f := range l.Files {
		out = append(out, f.Path)
	}
	return out
}

func TestSelectsTheFilesForOneRepo(t *testing.T) {
	src := newSource()
	got, err := labcontext.NewLoader(src, "o/context").Load(context.Background(), "o/orthanc")
	if err != nil {
		t.Fatal(err)
	}
	want := "lab/AGENTS.md lab/README.md lab/orthanc/x.md skills/a/SKILL.md skills/a/run.sh"
	if strings.Join(paths(got), " ") != want {
		t.Errorf("paths = %v, want %s", paths(got), want)
	}
	if got.SHA != "s1" {
		t.Errorf("SHA = %q", got.SHA)
	}
	for _, f := range got.Files {
		if f.Skill != strings.HasPrefix(f.Path, "skills/") || f.Exec != (f.Path == "skills/a/run.sh") {
			t.Errorf("%s: skill=%v exec=%v", f.Path, f.Skill, f.Exec)
		}
	}
}

func TestTheRepoDirectoryMatchIgnoresCase(t *testing.T) {
	got, err := labcontext.NewLoader(newSource(), "o/context").Load(context.Background(), "o/sandbox")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(paths(got), " "), "lab/sandbox/y.md") || strings.Contains(strings.Join(paths(got), " "), "orthanc/x.md") {
		t.Errorf("paths = %v", paths(got))
	}
}

func TestOverBudgetFailsBeforeAnyFetch(t *testing.T) {
	src := newSource()
	src.tree = append(src.tree, blob("skills/big.bin", labcontext.MaxBytes))
	_, err := labcontext.NewLoader(src, "o/context").Load(context.Background(), "o/orthanc")
	if !errors.Is(err, labcontext.ErrOverBudget) {
		t.Fatalf("err = %v", err)
	}
	if src.fetches != 0 {
		t.Errorf("fetched %d files before checking the budget", src.fetches)
	}
}

func TestTheSameSHAIsNotFetchedAgain(t *testing.T) {
	src := newSource()
	l := labcontext.NewLoader(src, "o/context")
	for range 2 {
		if _, err := l.Load(context.Background(), "o/orthanc"); err != nil {
			t.Fatal(err)
		}
	}
	first := src.fetches
	if _, err := l.Load(context.Background(), "o/sandbox"); err != nil {
		t.Fatal(err)
	}
	if src.trees != 1 || src.fetches != first+1 {
		t.Errorf("trees=%d fetches=%d (first %d): a known SHA must not be read again", src.trees, src.fetches, first)
	}
	src.sha = "s2"
	if _, err := l.Load(context.Background(), "o/orthanc"); err != nil || src.trees != 2 {
		t.Errorf("a new SHA must be read: trees=%d err=%v", src.trees, err)
	}
}

func TestAMissingFileIsAnError(t *testing.T) {
	src := newSource()
	delete(src.files, "AGENTS.md")
	if _, err := labcontext.NewLoader(src, "o/context").Load(context.Background(), "o/orthanc"); err == nil {
		t.Error("want an error")
	}
}

func TestATreeErrorIsAnError(t *testing.T) {
	src := newSource()
	src.treeErr = errors.New("boom")
	if _, err := labcontext.NewLoader(src, "o/context").Load(context.Background(), "o/orthanc"); err == nil {
		t.Error("want an error")
	}
}
