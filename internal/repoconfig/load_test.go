package repoconfig_test

import (
	"context"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/repoconfig"
)

type fakeSource struct {
	branch string
	sha    string
	files  map[string]string // by path, at any sha
	reads  []string          // FileAt calls, as sha:path
	heads  int
}

func (f *fakeSource) DefaultBranch(context.Context, string) (string, error) { return f.branch, nil }
func (f *fakeSource) HeadSHA(context.Context, string, string) (string, error) {
	f.heads++
	return f.sha, nil
}
func (f *fakeSource) FileAt(_ context.Context, _, sha, path string) ([]byte, bool, error) {
	f.reads = append(f.reads, sha+":"+path)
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
