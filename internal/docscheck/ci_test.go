package docscheck_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/yaml"
)

// notInCheck are the targets CI's check job runs that `make check` leaves out,
// because they build container images.
var notInCheck = []string{"image", "agent-image"}

var (
	makeCall    = regexp.MustCompile(`(?:\bmake|\$\(MAKE\))((?: +[a-z][a-z-]*)+)`)
	checkTarget = regexp.MustCompile(`(?m)^check:([^#\n]*).*\n((?:\t.*\n?)*)`)
)

type ciStep struct {
	Run  string `json:"run"`
	Uses string `json:"uses"`
}

// checkSteps returns the steps of the workflow's check job.
func checkSteps(t *testing.T, workflow string) []ciStep {
	t.Helper()
	var w struct {
		Jobs map[string]struct {
			Steps []ciStep `json:"steps"`
		} `json:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(workflow), &w); err != nil {
		t.Fatal(err)
	}
	return w.Jobs["check"].Steps
}

// ciTargets returns the make targets the workflow's check job runs. The
// golangci-lint action counts as the lint target.
func ciTargets(t *testing.T, workflow string) []string {
	t.Helper()
	var targets []string
	for _, s := range checkSteps(t, workflow) {
		if strings.HasPrefix(s.Uses, "golangci/golangci-lint-action@") {
			targets = append(targets, "lint")
		}
		for _, m := range makeCall.FindAllStringSubmatch(s.Run, -1) {
			targets = append(targets, strings.Fields(m[1])...)
		}
	}
	return targets
}

// missingFromCheck returns the targets that the Makefile's check target
// neither depends on nor calls, except those in notInCheck.
func missingFromCheck(makefile string, targets []string) []string {
	have := slices.Clone(notInCheck)
	if m := checkTarget.FindStringSubmatch(makefile); m != nil {
		have = append(have, strings.Fields(m[1])...)
		for _, line := range strings.Split(m[2], "\n") {
			if strings.Contains(line, "echo") {
				continue
			}
			for _, c := range makeCall.FindAllStringSubmatch(line, -1) {
				have = append(have, strings.Fields(c[1])...)
			}
		}
	}
	var missing []string
	for _, target := range targets {
		if !slices.Contains(have, target) {
			missing = append(missing, target)
		}
	}
	return missing
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMakeCheckRunsWhatCIsCheckJobRuns(t *testing.T) {
	targets := ciTargets(t, readFile(t, "../../.github/workflows/ci.yml"))
	if len(targets) == 0 {
		t.Fatal("found no make targets in ci.yml's check job")
	}
	for _, target := range missingFromCheck(readFile(t, "../../Makefile"), targets) {
		t.Errorf("CI's check job runs `make %s` but `make check` doesn't; add it there, or to notInCheck if it needs Docker", target)
	}
}

func TestATargetOnlyCIRunsIsReported(t *testing.T) {
	const workflow = `
jobs:
  check:
    steps:
      - run: make test
      - run: |
          echo hi
          make docs-build new-thing
      - uses: golangci/golangci-lint-action@abc
      - run: make image
  other:
    steps:
      - run: make elsewhere
`
	const makefile = "check: test ## Run it\n\t@$(MAKE) docs-build\n\nlint:\n\tgolangci-lint run\n"
	got := missingFromCheck(makefile, ciTargets(t, workflow))
	if want := []string{"new-thing", "lint"}; !reflect.DeepEqual(got, want) {
		t.Errorf("missing = %v, want %v", got, want)
	}
}

// Go trims its build cache unless trim.txt holds a Unix time less than a day
// old. See "The agent image downloads its tools" in docs/decisions.md.
func TestCIStopsGoTrimmingTheRestoredCache(t *testing.T) {
	steps := checkSteps(t, readFile(t, "../../.github/workflows/ci.yml"))
	setup := slices.IndexFunc(steps, func(s ciStep) bool {
		return strings.HasPrefix(s.Uses, "actions/setup-go@")
	})
	if setup < 0 {
		t.Fatal("found no actions/setup-go step in ci.yml's check job")
	}
	// Check what the step is before running it: any other step could be
	// `make test`, which would run this test again.
	if setup+1 == len(steps) || !strings.Contains(steps[setup+1].Run, "trim.txt") {
		t.Fatal("the step after actions/setup-go in ci.yml's check job must reset trim.txt in the Go build cache, or Go trims the restored cache mid-job")
	}

	cache := t.TempDir()
	trim := filepath.Join(cache, "trim.txt")
	old := strconv.FormatInt(time.Now().Add(-7*24*time.Hour).Unix(), 10)
	if err := os.WriteFile(trim, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-e", "-c", steps[setup+1].Run)
	cmd.Env = append(os.Environ(), "GOCACHE="+cache)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the step failed: %v\n%s", err, out)
	}

	got := strings.TrimSpace(readFile(t, trim))
	secs, err := strconv.ParseInt(got, 10, 64)
	if err != nil {
		t.Fatalf("trim.txt holds %q, want a Unix time in seconds", got)
	}
	if age := time.Since(time.Unix(secs, 0)); age.Abs() > time.Minute {
		t.Errorf("trim.txt holds a time %v from now, want the current time", age)
	}
}
