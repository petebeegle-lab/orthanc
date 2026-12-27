package docscheck_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// checkRepo is a temporary git repository holding the real Makefile, on a
// branch that has just left origin/main. Stub npm and curl come first on PATH,
// so `make check` neither builds the site nor uses the network. The repository
// already has its logcli binaries, and a stub go stands in for the tests.
type checkRepo struct {
	t      *testing.T
	dir    string
	npmLog string
	goLog  string
	env    []string
}

func newCheckRepo(t *testing.T) *checkRepo {
	t.Helper()
	bin := t.TempDir()
	r := &checkRepo{t: t, dir: t.TempDir(), npmLog: filepath.Join(bin, "npm.log"), goLog: filepath.Join(bin, "go.log")}

	// `make test` runs this from inside another make, and a git hook sets GIT_*:
	// neither may reach the make and git started here.
	r.env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return strings.HasPrefix(name, "GIT_") ||
			slices.Contains([]string{"MAKEFLAGS", "MFLAGS", "MAKELEVEL", "MAKEFILES"}, name)
	})
	r.env = append(r.env,
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"NPM_LOG="+r.npmLog, "GO_LOG="+r.goLog,
		"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid",
	)
	writeStub(t, filepath.Join(bin, "npm"), `echo "$*" >> "$NPM_LOG"`)
	writeStub(t, filepath.Join(bin, "curl"), `exit "${CURL_EXIT:-0}"`)
	writeStub(t, filepath.Join(bin, "go"), `if [ "$1" = env ]; then echo any; else echo "LOGCLI=$LOGCLI $*" >> "$GO_LOG"; fi`)

	makefile := readFile(t, "../../Makefile")
	r.write("Makefile", makefile)
	r.write(".gitignore", "/bin/\n")
	for _, v := range logcliVersion.FindAllStringSubmatch(makefile, -1) {
		r.write("bin/logcli-"+v[1], "a stub\n")
	}
	r.write("main.go", "package main\n")
	r.write("docs/page.md", "# Page\n")
	r.write("website/sidebars.ts", "export default {};\n")
	r.run("git", "init", "-q", "-b", "main")
	r.commit()
	r.run("git", "update-ref", "refs/remotes/origin/main", "HEAD")
	r.run("git", "checkout", "-q", "-b", "work")
	return r
}

// logcliVersion finds the versions of logcli that the Makefile pins.
var logcliVersion = regexp.MustCompile(`(?m)^LOGCLI_(?:MIN_)?VERSION := (\S+)$`)

func writeStub(t *testing.T, path, script string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil { //nolint:gosec // a stub command must be executable
		t.Fatal(err)
	}
}

func (r *checkRepo) write(name, content string) {
	r.t.Helper()
	path := filepath.Join(r.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *checkRepo) run(name string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = r.dir, r.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return string(out)
}

func (r *checkRepo) commit() {
	r.t.Helper()
	r.run("git", "add", "-A")
	r.run("git", "commit", "-q", "-m", "change")
}

// check runs `make check` without its tests, chart checks and lint, which would
// run this test again. It returns the output and whether the site was built.
func (r *checkRepo) check() (output string, built bool) {
	r.t.Helper()
	output = r.run("make", "-o", "test", "-o", "chart", "-o", "lint", "check")
	log, err := os.ReadFile(r.npmLog)
	if err != nil && !os.IsNotExist(err) {
		r.t.Fatal(err)
	}
	return output, strings.Contains(string(log), "run build")
}

const skippedUnchanged = "make check: SKIPPED docs-build: nothing in docs/ or website/ changed"

func TestMakeCheckSkipsTheDocsBuildWhenOnlyCodeChanged(t *testing.T) {
	r := newCheckRepo(t)
	r.write("main.go", "package main // committed\n")
	r.commit()
	r.write("main.go", "package main // not committed\n")
	r.write("new.go", "package main\n")

	out, built := r.check()
	if built {
		t.Error("the docs were built")
	}
	if !strings.Contains(out, skippedUnchanged) {
		t.Errorf("output = %q, want it to contain %q", out, skippedUnchanged)
	}
}

func TestMakeCheckBuildsTheDocsWhenTheSiteChanged(t *testing.T) {
	for name, change := range map[string]func(*checkRepo){
		"docs committed":        func(r *checkRepo) { r.write("docs/page.md", "# New\n"); r.commit() },
		"website committed":     func(r *checkRepo) { r.write("website/sidebars.ts", "// new\n"); r.commit() },
		"docs not committed":    func(r *checkRepo) { r.write("docs/page.md", "# New\n") },
		"website not committed": func(r *checkRepo) { r.write("website/sidebars.ts", "// new\n") },
		"docs staged":           func(r *checkRepo) { r.write("docs/page.md", "# New\n"); r.run("git", "add", "-A") },
		"docs deleted": func(r *checkRepo) {
			if err := os.Remove(filepath.Join(r.dir, "docs/page.md")); err != nil {
				r.t.Fatal(err)
			}
		},
		"docs untracked":    func(r *checkRepo) { r.write("docs/new.md", "# New\n") },
		"website untracked": func(r *checkRepo) { r.write("website/src/new.ts", "// new\n") },
	} {
		t.Run(name, func(t *testing.T) {
			r := newCheckRepo(t)
			change(r)
			if out, built := r.check(); !built {
				t.Errorf("the docs were not built; output = %q", out)
			}
		})
	}
}

func TestMakeCheckBuildsTheDocsWithoutOriginMain(t *testing.T) {
	r := newCheckRepo(t)
	r.run("git", "update-ref", "-d", "refs/remotes/origin/main")
	if out, built := r.check(); !built {
		t.Errorf("the docs were not built; output = %q", out)
	}
}

func TestMakeCheckIgnoresDocsMergedToMainAfterTheBranchLeft(t *testing.T) {
	r := newCheckRepo(t)
	r.run("git", "checkout", "-q", "main")
	r.write("docs/page.md", "# Moved on\n")
	r.commit()
	r.run("git", "update-ref", "refs/remotes/origin/main", "HEAD")
	r.run("git", "checkout", "-q", "work")
	r.write("main.go", "package main // changed\n")
	r.commit()

	out, built := r.check()
	if built || !strings.Contains(out, skippedUnchanged) {
		t.Errorf("built = %v, output = %q, want a skip saying %q", built, out, skippedUnchanged)
	}
}

func TestMakeCheckSaysWhenNpmCannotBeReached(t *testing.T) {
	r := newCheckRepo(t)
	r.env = append(r.env, "CURL_EXIT=6") // could not resolve host
	r.write("docs/page.md", "# New\n")

	const want = "make check: SKIPPED docs-build: the npm registry is unreachable from here. CI builds the docs."
	out, built := r.check()
	if built || !strings.Contains(out, want) {
		t.Errorf("built = %v, output = %q, want a skip saying %q", built, out, want)
	}
}

// dashboardTests returns how the dashboard's tests were run, or "" if they weren't.
func (r *checkRepo) dashboardTests() string {
	r.t.Helper()
	log, err := os.ReadFile(r.goLog)
	if err != nil && !os.IsNotExist(err) {
		r.t.Fatal(err)
	}
	return string(log)
}

func TestMakeCheckRunsTheDashboardQueriesOnBothVersionsOfLogcli(t *testing.T) {
	r := newCheckRepo(t)
	r.env = append(r.env, "CURL_EXIT=6") // the binaries are here, so it needs no network

	r.check()

	got := r.dashboardTests()
	versions := logcliVersion.FindAllStringSubmatch(readFile(t, "../../Makefile"), -1)
	if len(versions) != 2 {
		t.Fatalf("the Makefile pins logcli %d times, want the oldest supported and the newest", len(versions))
	}
	for _, v := range versions {
		if !strings.Contains(got, "/bin/logcli-"+v[1]) {
			t.Errorf("ran %q, want it to be given logcli %s", got, v[1])
		}
	}
	if !strings.Contains(got, "test") || !strings.Contains(got, "./internal/dashboard") {
		t.Errorf("ran %q, want the dashboard's tests", got)
	}
}

func TestMakeCheckSaysWhenLogcliCannotBeDownloaded(t *testing.T) {
	r := newCheckRepo(t)
	r.env = append(r.env, "CURL_EXIT=6")
	r.run("rm", "-r", "bin")

	const want = "make check: SKIPPED dashboard: GitHub is unreachable from here"
	out, _ := r.check()
	if ran := r.dashboardTests(); ran != "" || !strings.Contains(out, want) {
		t.Errorf("ran %q, output = %q, want a skip saying %q", ran, out, want)
	}
}

func TestADownloadThatFailsItsChecksumFailsMakeCheck(t *testing.T) {
	r := newCheckRepo(t)
	r.run("rm", "-r", "bin")
	// Writes junk for each -o, and a checksum that isn't the junk's.
	writeStub(t, filepath.Join(filepath.Dir(r.npmLog), "curl"), `while [ $# -gt 0 ]; do
  if [ "$1" = -o ]; then
    case "$2" in
      /dev/null) ;;
      *SHA256SUMS) printf '%064d  logcli-any-any.zip\n' 0 > "$2" ;;
      *) echo junk > "$2" ;;
    esac
    shift
  fi
  shift
done`)

	cmd := exec.Command("make", "-o", "test", "-o", "chart", "-o", "lint", "check")
	cmd.Dir, cmd.Env = r.dir, r.env
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "FAILED") {
		t.Errorf("err = %v, output = %s, want a failed checksum", err, out)
	}
	if left, _ := filepath.Glob(filepath.Join(r.dir, "bin", "*")); len(left) != 0 || r.dashboardTests() != "" {
		t.Errorf("bin holds %v and the tests ran %q, want neither", left, r.dashboardTests())
	}
}
