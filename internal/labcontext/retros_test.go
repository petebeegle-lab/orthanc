package labcontext_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/labcontext"
)

// required is the size of the files newSource gives a run on orthanc.
const required = 15

// addFile puts a file of size bytes in the fake context repo.
func (f *fakeSource) addFile(path string, size int) {
	f.tree = append(f.tree, blob(path, int64(size)))
	f.files[path] = strings.Repeat("x", size)
}

func load(t *testing.T, src *fakeSource, target string) labcontext.Loaded {
	t.Helper()
	got, err := labcontext.NewLoader(src, "o/context").Load(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func wantPaths(t *testing.T, got labcontext.Loaded, want ...string) {
	t.Helper()
	if !slices.Equal(paths(got), want) {
		t.Errorf("delivered %v, want %v", paths(got), want)
	}
}

func TestRetroPagesAreNeverDeliveredOrFetched(t *testing.T) {
	src := newSource()
	src.addFile("orthanc/retros/2026-12-01-7.md", 5)
	src.addFile("orthanc/retros/old/notes.md", 5)
	src.addFile("orthanc/guides/retros.md", 5)
	src.addFile("orthanc/retros.md", 5)
	got := load(t, src, "o/orthanc")
	wantPaths(t, got, "lab/AGENTS.md", "lab/README.md", "lab/orthanc/guides/retros.md", "lab/orthanc/retros.md",
		"lab/orthanc/x.md", "skills/a/SKILL.md", "skills/a/run.sh")
	if src.fetches != len(got.Files) {
		t.Errorf("fetched %d files to deliver %d", src.fetches, len(got.Files))
	}
}

func TestRetroPagesDoNotCountTowardsTheBudget(t *testing.T) {
	src := newSource()
	src.addFile("orthanc/retros/2026-12-01-7.md", labcontext.MaxBytes+1)
	if got := load(t, src, "o/orthanc"); got.Bytes != required {
		t.Errorf("Bytes = %d, want %d", got.Bytes, required)
	}
}

func TestRetroPagesAreLeftOutWhateverTheDirectorysCase(t *testing.T) {
	src := newSource()
	src.addFile("Sandbox/retros/x.md", 5)
	wantPaths(t, load(t, src, "o/sandbox"), "lab/AGENTS.md", "lab/README.md", "lab/sandbox/y.md", "skills/a/SKILL.md", "skills/a/run.sh")
}

func TestTheBudgetIsExactToTheByte(t *testing.T) {
	src := newSource()
	src.addFile("orthanc/big.md", labcontext.MaxBytes-required)
	if got := load(t, src, "o/orthanc"); got.Bytes != labcontext.MaxBytes {
		t.Errorf("Bytes = %d, want %d", got.Bytes, labcontext.MaxBytes)
	}

	src = newSource()
	src.addFile("orthanc/big.md", labcontext.MaxBytes-required+1)
	src.addFile("orthanc/retros/2026-12-01-7.md", 1000)
	_, err := labcontext.NewLoader(src, "o/context").Load(context.Background(), "o/orthanc")
	if !errors.Is(err, labcontext.ErrOverBudget) {
		t.Fatalf("err = %v", err)
	}
	// The retro page's 1000 bytes are not what is wrong.
	if !strings.Contains(err.Error(), "262145 bytes") {
		t.Errorf("err = %v, want only the selected files' size", err)
	}
	if src.fetches != 0 {
		t.Errorf("fetched %d files before checking the budget", src.fetches)
	}
}
