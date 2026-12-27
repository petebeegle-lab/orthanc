package repoconfig_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/repoconfig"
)

type fakeSource struct {
	branch string
	sha    string
	files  map[string]string // by path, at any sha
	reads  []string          // FileAt calls, as sha:path
	errs   map[string]error  // FileAt errors, by path
	heads  int
}

func (f *fakeSource) DefaultBranch(context.Context, string) (string, error) { return f.branch, nil }
func (f *fakeSource) HeadSHA(context.Context, string, string) (string, error) {
	f.heads++
	return f.sha, nil
}
func (f *fakeSource) FileAt(_ context.Context, _, sha, path string) ([]byte, bool, error) {
	f.reads = append(f.reads, sha+":"+path)
	if err := f.errs[path]; err != nil {
		return nil, false, err
	}
	s, ok := f.files[path]
	return []byte(s), ok, nil
}

const cfgYAML = "lanes:\n  building:\n    model: opus\n    prompt: .github/orthanc/building.md\n"

func TestLoaderReadsOncePerSHA(t *testing.T) {
	src := &fakeSource{branch: "main", sha: "s1", files: map[string]string{
		repoconfig.Path:               cfgYAML,
		".github/orthanc/building.md": "Use tabs.",
	}}
	l := repoconfig.NewLoader(src)
	ctx := context.Background()

	got, err := l.Load(ctx, "o/r")
	if err != nil || got.SHA != "s1" || got.Err != nil {
		t.Fatalf("Load = %+v, %v", got, err)
	}
	if got.Settings.Model(lane.Building, "x") != "opus" || got.Prompts[lane.Building] != "Use tabs." {
		t.Errorf("loaded = %+v", got)
	}
	if _, err := l.Load(ctx, "o/r"); err != nil {
		t.Fatal(err)
	}
	if len(src.reads) != 2 || src.heads != 2 {
		t.Errorf("reads = %v, head checks = %d; want the files read once and the head checked twice", src.reads, src.heads)
	}

	src.sha = "s2"
	src.files[".github/orthanc/building.md"] = "Use spaces."
	got, _ = l.Load(ctx, "o/r")
	if got.SHA != "s2" || got.Prompts[lane.Building] != "Use spaces." || len(src.reads) != 4 {
		t.Errorf("after a new SHA: %+v, reads %v", got, src.reads)
	}
	if !strings.HasPrefix(src.reads[2], "s2:") {
		t.Errorf("read at %q, want the new head SHA", src.reads[2])
	}
}

func TestLoaderReadsEveryAgentLanesPrompt(t *testing.T) {
	src := &fakeSource{branch: "main", sha: "s1", files: map[string]string{
		repoconfig.Path: "lanes:\n  refining:\n    prompt: r.md\n  planning:\n    prompt: p.md\n  building:\n    prompt: b.md\n",
		"r.md":          "Refine.", "p.md": "Plan.", "b.md": "Build.",
	}}
	got, err := repoconfig.NewLoader(src).Load(context.Background(), "o/r")
	if err != nil || got.Err != nil {
		t.Fatalf("Load = %+v, %v", got, err)
	}
	for l, want := range map[lane.Lane]string{lane.Refining: "Refine.", lane.Planning: "Plan.", lane.Building: "Build."} {
		if got.Prompts[l] != want {
			t.Errorf("%s prompt = %q, want %q", l, got.Prompts[l], want)
		}
	}
}

func TestLoaderMissingFileIsDefaults(t *testing.T) {
	src := &fakeSource{branch: "main", sha: "s1"}
	got, err := repoconfig.NewLoader(src).Load(context.Background(), "o/r")
	if err != nil || got.Err != nil || got.SHA != "s1" || got.Settings.AgentImage != "" || len(got.Settings.Lanes) != 0 {
		t.Errorf("Load = %+v, %v", got, err)
	}
}

func TestLoaderMissingPromptFallsBack(t *testing.T) {
	src := &fakeSource{branch: "main", sha: "s1", files: map[string]string{repoconfig.Path: cfgYAML}}
	got, err := repoconfig.NewLoader(src).Load(context.Background(), "o/r")
	if err != nil || got.Err != nil {
		t.Fatalf("Load = %+v, %v", got, err)
	}
	if _, ok := got.Prompts[lane.Building]; ok || len(got.MissingPrompts) != 1 || got.MissingPrompts[0] != ".github/orthanc/building.md" {
		t.Errorf("loaded = %+v", got)
	}
}

func TestLoaderInvalidFile(t *testing.T) {
	src := &fakeSource{branch: "main", sha: "s1", files: map[string]string{repoconfig.Path: "bogus: 1\n"}}
	l := repoconfig.NewLoader(src)
	got, err := l.Load(context.Background(), "o/r")
	if err != nil || got.Err == nil || got.SHA != "s1" {
		t.Fatalf("Load = %+v, %v", got, err)
	}
	_, _ = l.Load(context.Background(), "o/r")
	if len(src.reads) != 1 {
		t.Errorf("an invalid file was read again at the same SHA: %v", src.reads)
	}
}

// A file that can never be read at this commit is the repo owner's to fix, so
// it is invalid settings, cached like any other, and not a GitHub outage.
func TestLoaderUnusableFilesAreInvalid(t *testing.T) {
	const prompt = ".github/orthanc/building.md"
	for _, tc := range []struct {
		name, path string
		err        error
		reads      int
	}{
		{"settings too large", repoconfig.Path, gh.ErrTooLarge, 1},
		{"prompt too large", prompt, gh.ErrTooLarge, 2},
		{"prompt is a directory", prompt, gh.ErrNotFile, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := &fakeSource{branch: "main", sha: "s1",
				files: map[string]string{repoconfig.Path: cfgYAML},
				errs:  map[string]error{tc.path: fmt.Errorf("GET x: %w", tc.err)}}
			l := repoconfig.NewLoader(src)
			for range 2 {
				got, err := l.Load(context.Background(), "o/r")
				if err != nil || got.SHA != "s1" || !errors.Is(got.Err, tc.err) || !strings.Contains(got.Err.Error(), tc.path) {
					t.Fatalf("Load = %+v, %v; want invalid settings naming %s", got, err, tc.path)
				}
			}
			if len(src.reads) != tc.reads {
				t.Errorf("reads = %v, want each file read once per SHA", src.reads)
			}
		})
	}
}

func TestLoaderOutageIsNotCached(t *testing.T) {
	src := &fakeSource{branch: "main", sha: "s1", errs: map[string]error{repoconfig.Path: errors.New("502")}}
	l := repoconfig.NewLoader(src)
	if _, err := l.Load(context.Background(), "o/r"); err == nil {
		t.Fatal("an unreachable GitHub was reported as settings")
	}
	src.errs = nil
	if got, err := l.Load(context.Background(), "o/r"); err != nil || got.Err != nil {
		t.Errorf("after recovery: %+v, %v", got, err)
	}
}
