package docscheck_test

import (
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// notInCheck are the targets CI's check job runs that `make check` leaves out,
// because they build container images.
var notInCheck = []string{"image", "agent-image"}

var (
	makeCall    = regexp.MustCompile(`(?:\bmake|\$\(MAKE\))((?: +[a-z][a-z-]*)+)`)
	checkTarget = regexp.MustCompile(`(?m)^check:([^#\n]*).*\n((?:\t.*\n?)*)`)
)

// ciTargets returns the make targets the workflow's check job runs. The
// golangci-lint action counts as the lint target.
func ciTargets(t *testing.T, workflow string) []string {
	t.Helper()
	var w struct {
		Jobs map[string]struct {
			Steps []struct {
				Run  string `json:"run"`
				Uses string `json:"uses"`
			} `json:"steps"`
		} `json:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(workflow), &w); err != nil {
		t.Fatal(err)
	}
	var targets []string
	for _, s := range w.Jobs["check"].Steps {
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
