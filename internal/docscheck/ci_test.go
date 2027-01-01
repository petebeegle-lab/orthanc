package docscheck_test

import (
	"maps"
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

// notInCheck are the targets CI's jobs run that `make check` leaves out,
// because they build container images.
var notInCheck = []string{"image", "agent-image"}

var (
	makeCall    = regexp.MustCompile(`(?:\bmake|\$\(MAKE\))((?: +[a-z][a-z-]*)+)`)
	checkTarget = regexp.MustCompile(`(?m)^check:([^#\n]*).*\n((?:\t.*\n?)*)`)
)

// ciJob is what these tests read of a workflow job.
type ciJob struct {
	If              string   `json:"if"`
	Needs           []string `json:"needs"`
	ContinueOnError any      `json:"continue-on-error"`
	Steps           []ciStep `json:"steps"`
}

// ciStep is what these tests read of a workflow step.
type ciStep struct {
	Run             string            `json:"run"`
	Uses            string            `json:"uses"`
	Env             map[string]string `json:"env"`
	ContinueOnError any               `json:"continue-on-error"`
}

// ciJobs returns the workflow's jobs by name.
func ciJobs(t *testing.T, workflow string) map[string]ciJob {
	t.Helper()
	var w struct {
		Jobs map[string]ciJob `json:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(workflow), &w); err != nil {
		t.Fatal(err)
	}
	return w.Jobs
}

// ciTargets returns the make targets the workflow's jobs run, sorted. The
// golangci-lint action counts as the lint target.
func ciTargets(t *testing.T, workflow string) []string {
	t.Helper()
	var targets []string
	for _, job := range ciJobs(t, workflow) {
		for _, s := range job.Steps {
			if strings.HasPrefix(s.Uses, "golangci/golangci-lint-action@") {
				targets = append(targets, "lint")
			}
			for _, m := range makeCall.FindAllStringSubmatch(s.Run, -1) {
				targets = append(targets, strings.Fields(m[1])...)
			}
		}
	}
	slices.Sort(targets)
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

func TestMakeCheckRunsWhatCIRuns(t *testing.T) {
	targets := ciTargets(t, readFile(t, "../../.github/workflows/ci.yml"))
	if len(targets) == 0 {
		t.Fatal("found no make targets in ci.yml")
	}
	for _, target := range missingFromCheck(readFile(t, "../../Makefile"), targets) {
		t.Errorf("CI runs `make %s` but `make check` doesn't; add it there, or to notInCheck if it needs Docker", target)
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
	if want := []string{"elsewhere", "lint", "new-thing"}; !reflect.DeepEqual(got, want) {
		t.Errorf("missing = %v, want %v", got, want)
	}
}

// Without merge_group, `check` never reports in the merge queue and nothing
// merges. YAML reads the key `on` as true.
func TestCIRunsInTheMergeQueue(t *testing.T) {
	var w struct {
		On map[string]any `json:"true"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, "../../.github/workflows/ci.yml")), &w); err != nil {
		t.Fatal(err)
	}
	filter, ok := w.On["merge_group"]
	if !ok || filter != nil {
		t.Errorf("ci.yml's merge_group trigger = %v (present: %v), want it there with no filter", filter, ok)
	}
}

// check is the required status on main, so it has to wait for every other job
// and run even when one fails: GitHub counts a skipped check as a pass.
func TestCheckNeedsEveryOtherJob(t *testing.T) {
	jobs := ciJobs(t, readFile(t, "../../.github/workflows/ci.yml"))
	check, ok := jobs["check"]
	if !ok {
		t.Fatal("ci.yml has no check job, the required status on main")
	}
	var others []string
	for name, job := range jobs {
		if name != "check" {
			others = append(others, name)
		}
		if job.ContinueOnError != nil {
			t.Errorf("job %s sets continue-on-error, which reports a failure as a success", name)
		}
		for _, s := range job.Steps {
			if s.ContinueOnError != nil {
				t.Errorf("a step in job %s sets continue-on-error, which reports a failure as a success", name)
			}
		}
	}
	if len(others) == 0 {
		t.Error("ci.yml has no jobs for check to wait for")
	}
	slices.Sort(others)
	needs := slices.Sorted(slices.Values(check.Needs))
	if !slices.Equal(needs, others) {
		t.Errorf("check needs %v, want every other job: %v", needs, others)
	}
	if check.If != "always()" {
		t.Errorf("check runs if %q, want always(): a skipped check counts as a pass", check.If)
	}
}

// A pull request's runs share a concurrency group, so a new push cancels the
// run for its previous commit. Every other run, on main or in the merge queue,
// has no pull request number and must fall back to a group of its own. If two
// queued runs shared one, the second would cancel the first, and `check` would
// fail for a pull request with nothing wrong.
func TestCIRunsWithNoPullRequestNeverCancelEachOther(t *testing.T) {
	var w struct {
		Concurrency struct {
			Group string `json:"group"`
		} `json:"concurrency"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, "../../.github/workflows/ci.yml")), &w); err != nil {
		t.Fatal(err)
	}
	if got, want := w.Concurrency.Group, "ci-${{ github.event.pull_request.number || github.run_id }}"; got != want {
		t.Errorf("ci.yml's concurrency group = %q, want %q", got, want)
	}
}

// This runs the gate's own script, with bash's options as GitHub sets them.
// Only a real run shows that GitHub fills in RESULTS.
func TestCheckPassesOnlyIfEveryJobSucceeded(t *testing.T) {
	steps := ciJobs(t, readFile(t, "../../.github/workflows/ci.yml"))["check"].Steps
	if len(steps) != 1 {
		t.Fatalf("check has %d steps, want only the gate", len(steps))
	}
	gate := steps[0]
	if got, want := gate.Env["RESULTS"], "${{ join(needs.*.result, ' ') }}"; got != want {
		t.Fatalf("the gate's RESULTS = %q, want %q", got, want)
	}
	for _, tc := range []struct {
		results string
		pass    bool
	}{
		{"success success success success", true},
		{"failure success success success", false},
		{"success cancelled success success", false},
		{"success success success skipped", false},
	} {
		t.Run(tc.results, func(t *testing.T) {
			cmd := exec.Command("bash", "-e", "-c", gate.Run)
			cmd.Env = append(os.Environ(), "RESULTS="+tc.results)
			out, err := cmd.CombinedOutput()
			if passed := err == nil; passed != tc.pass {
				t.Errorf("passed = %v, want %v (%v)\n%s", passed, tc.pass, err, out)
			}
		})
	}
}

// Go trims its build cache unless trim.txt holds a Unix time less than a day
// old, and a restored cache keeps its old timestamps. So every job that sets
// up Go must reset trim.txt straight after, before anything builds. See "CI
// runs parallel jobs behind `check`" in docs/decisions.md.
func TestCIStopsGoTrimmingTheRestoredCache(t *testing.T) {
	jobs := ciJobs(t, readFile(t, "../../.github/workflows/ci.yml"))
	found := false
	for _, name := range slices.Sorted(maps.Keys(jobs)) {
		steps := jobs[name].Steps
		setup := slices.IndexFunc(steps, func(s ciStep) bool {
			return strings.HasPrefix(s.Uses, "actions/setup-go@")
		})
		if setup < 0 {
			continue
		}
		found = true
		t.Run(name, func(t *testing.T) {
			// Check what the step is before running it: any other step could
			// be `make test`, which would run this test again.
			if setup+1 == len(steps) || !strings.Contains(steps[setup+1].Run, "trim.txt") {
				t.Fatalf("the step after actions/setup-go in job %s must reset trim.txt in the Go build cache, or Go trims the restored cache mid-job", name)
			}
			step := steps[setup+1].Run

			// A cache older than 5 days: trim.txt holds an old time.
			cache := t.TempDir()
			trim := filepath.Join(cache, "trim.txt")
			old := strconv.FormatInt(time.Now().Add(-7*24*time.Hour).Unix(), 10)
			if err := os.WriteFile(trim, []byte(old), 0o644); err != nil {
				t.Fatal(err)
			}
			runTrimStep(t, step, cache)
			assertFreshTrim(t, trim)

			// A cold cache: the directory doesn't exist yet.
			cold := filepath.Join(t.TempDir(), "go-build")
			runTrimStep(t, step, cold)
			assertFreshTrim(t, filepath.Join(cold, "trim.txt"))
		})
	}
	if !found {
		t.Fatal("found no actions/setup-go step in ci.yml")
	}
}

func runTrimStep(t *testing.T, step, cache string) {
	t.Helper()
	cmd := exec.Command("bash", "-e", "-c", step)
	cmd.Env = append(os.Environ(), "GOCACHE="+cache)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the step failed: %v\n%s", err, out)
	}
}

func assertFreshTrim(t *testing.T, trim string) {
	t.Helper()
	got := strings.TrimSpace(readFile(t, trim))
	secs, err := strconv.ParseInt(got, 10, 64)
	if err != nil {
		t.Fatalf("trim.txt holds %q, want a Unix time in seconds", got)
	}
	if age := time.Since(time.Unix(secs, 0)); age.Abs() > time.Minute {
		t.Errorf("trim.txt holds a time %v from now, want the current time", age)
	}
}
