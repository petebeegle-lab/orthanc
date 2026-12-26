package agent_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agent"
)

// These tests run the script the agent image ships, build/agent/setup.sh.

// goHome gives the test an empty home for Go, as each run has, and returns the
// build cache Go uses there. Nothing may reach the network.
func goHome(t *testing.T) string {
	t.Helper()
	// With telemetry on, go leaves a process behind that writes to the home while
	// the test deletes it.
	home := writeFiles(t, t.TempDir(), map[string]string{".config/go/telemetry/mode": "off"})
	t.Setenv("HOME", home)
	for _, name := range []string{"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "GOCACHE", "GOMODCACHE", "GOPATH", "GOFLAGS"} {
		t.Setenv(name, "")
	}
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	return filepath.Join(home, ".cache", "go-build")
}

// writeFiles writes files, named by their path under dir, and returns dir.
func writeFiles(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// goRepo returns a repository whose module has no dependencies.
func goRepo(t *testing.T) string {
	t.Helper()
	return writeFiles(t, t.TempDir(), map[string]string{
		"go.mod": "module example.com/repo\n\ngo 1.27\n",
		"p.go":   "package p\n",
	})
}

// runSetupScript runs the shipped script in repo with seed as the image's
// build cache, and returns what it printed. Setup must succeed.
func runSetupScript(t *testing.T, repo, seed string) string {
	t.Helper()
	script, err := filepath.Abs("../../build/agent/setup.sh")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ORTHANC_GO_CACHE_SEED", seed)
	var out, errOut bytes.Buffer
	if err := agent.RunSetup(t.Context(), script, repo, &out, &errOut); err != nil {
		t.Fatalf("setup failed: %v\n%s", err, out.String()+errOut.String())
	}
	return out.String() + errOut.String()
}

func TestSetupGivesAGoRepoTheImagesBuildCache(t *testing.T) {
	cache := goHome(t)
	seed := writeFiles(t, t.TempDir(), map[string]string{"ab/entry-a": "compiled"})
	out := runSetupScript(t, goRepo(t), seed)
	got, err := os.ReadFile(filepath.Join(cache, "ab", "entry-a"))
	if err != nil || string(got) != "compiled" {
		t.Errorf("entry in Go's build cache = %q, %v; want the image's copy\n%s", got, err, out)
	}
}

// Go deletes build cache entries unused for 5 days, going by their timestamps,
// and an image is often older than that.
func TestSetupsBuildCacheSurvivesGosTrimming(t *testing.T) {
	cache := goHome(t)
	old := time.Now().Add(-10 * 24 * time.Hour)
	seed := writeFiles(t, t.TempDir(), map[string]string{
		"ab/entry-a": "compiled",
		"trim.txt":   strconv.FormatInt(old.Unix(), 10),
	})
	for _, name := range []string{"ab/entry-a", "trim.txt"} {
		if err := os.Chtimes(filepath.Join(seed, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	repo := goRepo(t)
	out := runSetupScript(t, repo, seed)

	build := exec.CommandContext(t.Context(), "go", "build", "./...")
	build.Dir = repo
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, b)
	}
	trimmed, err := os.ReadFile(filepath.Join(cache, "trim.txt"))
	if err != nil || strings.TrimSpace(string(trimmed)) == strconv.FormatInt(old.Unix(), 10) {
		t.Fatalf("go build didn't trim the cache (trim.txt = %q, %v), so this test shows nothing", trimmed, err)
	}
	if _, err := os.Stat(filepath.Join(cache, "ab", "entry-a")); err != nil {
		t.Errorf("Go trimmed the image's entry: %v\n%s", err, out)
	}
}

func TestSetupSucceedsWithoutTheImagesBuildCache(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(t *testing.T, cache, seed string)
		want    string
	}{
		"the image has none": {
			prepare: func(t *testing.T, _, seed string) {
				if err := os.RemoveAll(seed); err != nil {
					t.Fatal(err)
				}
			},
			want: "no Go build cache at",
		},
		"the copy fails": {
			// cp can't replace a file with a directory, even as root.
			prepare: func(t *testing.T, cache, _ string) {
				writeFiles(t, cache, map[string]string{"clash": "a file"})
			},
			want: "copying the Go build cache failed",
		},
	} {
		t.Run(name, func(t *testing.T) {
			cache := goHome(t)
			seed := writeFiles(t, t.TempDir(), map[string]string{"clash/entry-a": "compiled"})
			tc.prepare(t, cache, seed)
			out := runSetupScript(t, goRepo(t), seed)
			if !strings.Contains(out, tc.want) {
				t.Errorf("setup printed %q, want it to say %q", out, tc.want)
			}
			if !strings.Contains(out, "go mod download done") {
				t.Errorf("setup printed %q, want it to go on to the module download", out)
			}
		})
	}
}

func TestSetupLeavesARepoWithoutGoAlone(t *testing.T) {
	cache := goHome(t)
	seed := writeFiles(t, t.TempDir(), map[string]string{"ab/entry-a": "compiled"})
	repo := writeFiles(t, t.TempDir(), map[string]string{"package.json": "{}"})
	out := runSetupScript(t, repo, seed)
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Errorf("Go's build cache exists (stat: %v), want none", err)
	}
	if out != "" {
		t.Errorf("setup printed %q, want nothing", out)
	}
}
