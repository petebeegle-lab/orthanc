package docscheck_test

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

const agentDockerfile = "build/agent/Dockerfile"

// renovateConfig is the part of renovate.json these tests read.
type renovateConfig struct {
	CustomManagers []customManager `json:"customManagers"`
	PackageRules   []struct {
		MatchDepNames               []string `json:"matchDepNames"`
		DependencyDashboardApproval *bool    `json:"dependencyDashboardApproval"`
	} `json:"packageRules"`
}

type customManager struct {
	ManagerFilePatterns []string `json:"managerFilePatterns"`
	MatchStrings        []string `json:"matchStrings"`
	DepNameTemplate     string   `json:"depNameTemplate"`
}

// pin is a version a custom manager found. line is the text of the line that
// holds the version.
type pin struct{ depName, version, line string }

func readRenovate(t *testing.T) renovateConfig {
	t.Helper()
	var c renovateConfig
	if err := json.Unmarshal([]byte(readFile(t, "../../renovate.json")), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// covers reports whether the manager reads the file. Renovate treats a pattern
// in slashes as a regular expression and any other as a glob. renovate.json
// uses only expressions and plain paths, so globs aren't handled here.
func (m customManager) covers(t *testing.T, path string) bool {
	t.Helper()
	return slices.ContainsFunc(m.ManagerFilePatterns, func(p string) bool {
		if len(p) > 1 && strings.HasPrefix(p, "/") && strings.HasSuffix(p, "/") {
			return regexp.MustCompile(p[1 : len(p)-1]).MatchString(path)
		}
		return p == path
	})
}

// pins runs the custom managers that read path over its content.
func (c renovateConfig) pins(t *testing.T, path, content string) []pin {
	t.Helper()
	var pins []pin
	for _, m := range c.CustomManagers {
		if !m.covers(t, path) {
			continue
		}
		for _, s := range m.MatchStrings {
			re := regexp.MustCompile(s)
			value := re.SubexpIndex("currentValue")
			if value < 0 {
				t.Fatalf("matchString %q has no currentValue group", s)
			}
			for _, loc := range re.FindAllStringSubmatchIndex(content, -1) {
				p := pin{depName: m.DepNameTemplate, version: content[loc[2*value]:loc[2*value+1]]}
				if i := re.SubexpIndex("depName"); i >= 0 {
					p.depName = content[loc[2*i]:loc[2*i+1]]
				}
				start := strings.LastIndex(content[:loc[2*value]], "\n") + 1
				p.line, _, _ = strings.Cut(content[start:], "\n")
				pins = append(pins, p)
			}
		}
	}
	return pins
}

// needsApproval reports whether a new version of depName waits on the
// dashboard. As in Renovate, the last rule that matches wins.
func (c renovateConfig) needsApproval(depName string) bool {
	approval := false
	for _, r := range c.PackageRules {
		if r.DependencyDashboardApproval != nil && slices.Contains(r.MatchDepNames, depName) {
			approval = *r.DependencyDashboardApproval
		}
	}
	return approval
}

var (
	versionArg  = regexp.MustCompile(`(?m)^ARG (\w+_VERSION)=.*$`)
	checksumArg = regexp.MustCompile(`(?m)^ARG (\w+)_SHA256\w*=`)
)

// unmatchedArgs returns the Dockerfile's pinned *_VERSION arguments that no
// custom manager finds. VERSION is orthanc's own, so it doesn't count.
func unmatchedArgs(t *testing.T, c renovateConfig, dockerfile string) []string {
	t.Helper()
	pins := c.pins(t, agentDockerfile, dockerfile)
	var missing []string
	for _, m := range versionArg.FindAllStringSubmatch(dockerfile, -1) {
		if !slices.ContainsFunc(pins, func(p pin) bool { return p.line == m[0] }) {
			missing = append(missing, m[1])
		}
	}
	return missing
}

// actionVersions returns the `version` input of each step in the workflow that
// uses the action.
func actionVersions(t *testing.T, workflow, action string) []string {
	t.Helper()
	var w struct {
		Jobs map[string]struct {
			Steps []struct {
				Uses string `json:"uses"`
				With struct {
					Version string `json:"version"`
				} `json:"with"`
			} `json:"steps"`
		} `json:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(workflow), &w); err != nil {
		t.Fatal(err)
	}
	var versions []string
	for _, j := range w.Jobs {
		for _, s := range j.Steps {
			if strings.HasPrefix(s.Uses, action+"@") {
				versions = append(versions, s.With.Version)
			}
		}
	}
	return versions
}

// workflows returns each workflow's content, keyed by its path in the repo.
func workflows(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob("../../.github/workflows/*.y*ml")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, f := range files {
		found[".github/workflows/"+filepath.Base(f)] = readFile(t, f)
	}
	return found
}

func TestRenovateFindsEveryToolInTheAgentDockerfile(t *testing.T) {
	dockerfile := readFile(t, "../../"+agentDockerfile)
	if !versionArg.MatchString(dockerfile) {
		t.Fatal("found no *_VERSION arguments in the agent Dockerfile")
	}
	for _, arg := range unmatchedArgs(t, readRenovate(t), dockerfile) {
		t.Errorf("Renovate won't update %s; put a `# renovate: datasource=... depName=...` comment on the line above it", arg)
	}
}

func TestAnUnannotatedToolIsReported(t *testing.T) {
	dockerfile := readFile(t, "../../"+agentDockerfile) + "\nARG NEW_TOOL_VERSION=1.2.3\nARG VERSION=dev\n"
	got := unmatchedArgs(t, readRenovate(t), dockerfile)
	if want := []string{"NEW_TOOL_VERSION"}; !reflect.DeepEqual(got, want) {
		t.Errorf("unmatched = %v, want %v", got, want)
	}
}

func TestRenovateFindsKoInEveryWorkflow(t *testing.T) {
	c := readRenovate(t)
	steps := 0
	for path, content := range workflows(t) {
		want := actionVersions(t, content, "ko-build/setup-ko")
		steps += len(want)
		var got []string
		for _, p := range c.pins(t, path, content) {
			if p.depName == "ko-build/ko" {
				got = append(got, p.version)
			}
		}
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: Renovate finds ko versions %q, the setup-ko steps pin %q", path, got, want)
		}
	}
	if steps == 0 {
		t.Fatal("found no setup-ko steps in the workflows")
	}
}

func TestAToolHasOneVersionEverywhere(t *testing.T) {
	c := readRenovate(t)
	for _, tool := range []struct {
		depName, action string
		pins            int
	}{
		{"ko-build/ko", "ko-build/setup-ko", 3},
		{"golangci/golangci-lint", "golangci/golangci-lint-action", 2},
	} {
		var versions []string
		for _, p := range c.pins(t, agentDockerfile, readFile(t, "../../"+agentDockerfile)) {
			if p.depName == tool.depName {
				versions = append(versions, strings.TrimPrefix(p.version, "v"))
			}
		}
		for _, content := range workflows(t) {
			for _, v := range actionVersions(t, content, tool.action) {
				versions = append(versions, strings.TrimPrefix(v, "v"))
			}
		}
		if len(versions) != tool.pins {
			t.Errorf("%s is pinned %d times (%q), want %d", tool.depName, len(versions), versions, tool.pins)
		}
		if len(slices.Compact(slices.Clone(versions))) > 1 {
			t.Errorf("%s has different versions: %q", tool.depName, versions)
		}
	}
}

// Renovate can't work out a checksum pinned in the Dockerfile, so it must not
// open a pull request for such a tool by itself.
func TestAToolPinnedWithAChecksumNeedsApproval(t *testing.T) {
	c := readRenovate(t)
	dockerfile := readFile(t, "../../"+agentDockerfile)
	args := checksumArg.FindAllStringSubmatch(dockerfile, -1)
	if len(args) == 0 {
		t.Fatal("found no *_SHA256* arguments in the agent Dockerfile")
	}
	pins := c.pins(t, agentDockerfile, dockerfile)
	for _, m := range args {
		i := slices.IndexFunc(pins, func(p pin) bool { return strings.HasPrefix(p.line, "ARG "+m[1]+"_VERSION=") })
		if i < 0 {
			t.Errorf("%s has a checksum, but Renovate finds no %s_VERSION", m[1], m[1])
			continue
		}
		if !c.needsApproval(pins[i].depName) {
			t.Errorf("%s has a pinned checksum; set dependencyDashboardApproval for %s in renovate.json", m[1], pins[i].depName)
		}
	}
}

// The oldest supported version is a promise in the docs, so only a person
// raises it.
func TestRenovateUpdatesOnlyTheNewestLogcli(t *testing.T) {
	makefile := readFile(t, "../../Makefile")
	var got []string
	for _, p := range readRenovate(t).pins(t, "Makefile", makefile) {
		name, _, _ := strings.Cut(p.line, " ")
		got = append(got, p.depName+" "+name)
	}
	if want := []string{"grafana/loki LOGCLI_VERSION"}; !slices.Equal(got, want) {
		t.Errorf("Renovate updates %q in the Makefile, want %q", got, want)
	}
}
