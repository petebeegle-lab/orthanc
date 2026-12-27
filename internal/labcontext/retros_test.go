package labcontext_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/labcontext"
)

// newSource gives orthanc 15 bytes of files that must be delivered.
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

// retros are the delivered retro pages, sorted by path.
func retros(l labcontext.Loaded) []string {
	var out []string
	for _, p := range paths(l) {
		if strings.Contains(p, "/retros/") {
			out = append(out, p)
		}
	}
	return out
}

func wantPaths(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestRetrosOverTheBudgetLeaveOutTheOldest(t *testing.T) {
	src := newSource()
	for day := 1; day <= 6; day++ {
		src.addFile(fmt.Sprintf("orthanc/retros/2026-12-0%d-7.md", day), 60<<10)
	}
	got := load(t, src, "o/orthanc")
	wantPaths(t, "delivered", retros(got),
		"lab/orthanc/retros/2026-12-03-7.md", "lab/orthanc/retros/2026-12-04-7.md",
		"lab/orthanc/retros/2026-12-05-7.md", "lab/orthanc/retros/2026-12-06-7.md")
	wantPaths(t, "LeftOut", got.LeftOut, "orthanc/retros/2026-12-02-7.md", "orthanc/retros/2026-12-01-7.md")
	if got.Bytes != required+4*(60<<10) {
		t.Errorf("Bytes = %d", got.Bytes)
	}
	if !slices.IsSorted(paths(got)) {
		t.Errorf("files are not sorted by path: %v", paths(got))
	}
	if src.fetches != len(got.Files) {
		t.Errorf("fetched %d files to deliver %d: a page left out must not be read", src.fetches, len(got.Files))
	}
}

func TestRetrosThatFitToTheByteAreAllDelivered(t *testing.T) {
	src := newSource()
	src.addFile("orthanc/retros/2026-12-01-1.md", 1000)
	src.addFile("orthanc/retros/2026-12-02-2.md", labcontext.MaxBytes-required-1000)
	got := load(t, src, "o/orthanc")
	if got.Bytes != labcontext.MaxBytes || len(retros(got)) != 2 {
		t.Errorf("Bytes = %d, retros = %v", got.Bytes, retros(got))
	}
	wantPaths(t, "LeftOut", got.LeftOut)

	src = newSource()
	src.addFile("orthanc/retros/2026-12-01-1.md", 1001)
	src.addFile("orthanc/retros/2026-12-02-2.md", labcontext.MaxBytes-required-1000)
	wantPaths(t, "LeftOut, one byte over", load(t, src, "o/orthanc").LeftOut, "orthanc/retros/2026-12-01-1.md")
}

func TestRequiredFilesOverTheBudgetFailWhateverTheRetros(t *testing.T) {
	src := newSource()
	src.addFile("orthanc/big.md", labcontext.MaxBytes)
	src.addFile("orthanc/retros/2026-12-01-1.md", 5)
	_, err := labcontext.NewLoader(src, "o/context").Load(context.Background(), "o/orthanc")
	if !errors.Is(err, labcontext.ErrOverBudget) {
		t.Fatalf("err = %v", err)
	}
	// 262144 + 15: the retro's 5 bytes are not what is wrong.
	if !strings.Contains(err.Error(), "262159 bytes") {
		t.Errorf("err = %v, want only the required files' size", err)
	}
	if src.fetches != 0 {
		t.Errorf("fetched %d files before checking the budget", src.fetches)
	}
}

func TestAnOversizedRetroDoesNotPushOutOlderOnes(t *testing.T) {
	src := newSource()
	src.addFile("orthanc/retros/2026-12-01-1.md", 10)
	src.addFile("orthanc/retros/2026-12-02-2.md", 10)
	src.addFile("orthanc/retros/2026-12-03-3.md", labcontext.MaxBytes)
	got := load(t, src, "o/orthanc")
	wantPaths(t, "delivered", retros(got), "lab/orthanc/retros/2026-12-01-1.md", "lab/orthanc/retros/2026-12-02-2.md")
	wantPaths(t, "LeftOut", got.LeftOut, "orthanc/retros/2026-12-03-3.md")
}

func TestUndatedRetrosGoFirstAndTheTreeOrderDoesNotMatter(t *testing.T) {
	const page = 100 << 10 // two fit
	pages := []string{
		"orthanc/retros/zz.md", "orthanc/retros/2026-13-45-9.md", // no valid date
		"orthanc/retros/2026-12-02-b.md", "orthanc/retros/2026-12-02-a.md", "orthanc/retros/2026-12-02-c.md",
	}
	for range 2 {
		src := newSource()
		for _, p := range pages {
			src.addFile(p, page)
		}
		got := load(t, src, "o/orthanc")
		wantPaths(t, "delivered", retros(got), "lab/orthanc/retros/2026-12-02-a.md", "lab/orthanc/retros/2026-12-02-b.md")
		wantPaths(t, "LeftOut", got.LeftOut,
			"orthanc/retros/2026-12-02-c.md", "orthanc/retros/2026-13-45-9.md", "orthanc/retros/zz.md")
		slices.Reverse(pages)
	}
}

func TestOnlyTheTargetReposRetrosAreSelected(t *testing.T) {
	src := newSource()
	src.addFile("Sandbox/retros/2026-12-01-1.md", labcontext.MaxBytes)
	src.addFile("Sandbox/retros/2026-12-02-2.md", 10)
	src.addFile("orthanc/retros/2026-12-03-3.md", labcontext.MaxBytes)
	src.addFile("retros/2026-12-04-4.md", labcontext.MaxBytes)
	got := load(t, src, "o/sandbox")
	wantPaths(t, "delivered", retros(got), "lab/sandbox/retros/2026-12-02-2.md")
	wantPaths(t, "LeftOut", got.LeftOut, "Sandbox/retros/2026-12-01-1.md")
}
