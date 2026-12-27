// Package repoconfig reads a target repo's .github/orthanc.yaml: the model,
// effort, time limit and extra prompt for each agent lane, and an image for the
// setup and claude steps. See docs/config.md and docs/decisions.md, "Config
// and prompts come from the default branch".
package repoconfig

import (
	"bytes"
	"cmp"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// Path is where a repo keeps its settings, on its default branch.
const Path = ".github/orthanc.yaml"

// LaneSettings are one agent lane's settings. A zero field means unset.
type LaneSettings struct {
	Model   string
	Effort  string        // one of efforts
	Timeout time.Duration // already clamped to runner.MaxDeadline
	Prompt  string        // a repo-relative path
}

// Settings are a repo's parsed settings. The zero value is the built-in
// defaults.
type Settings struct {
	Lanes      map[lane.Lane]LaneSettings
	AgentImage string // for the setup and claude steps only
}

// Model is the model for l: the repo's, else def.
func (s Settings) Model(l lane.Lane, def string) string {
	if m := s.Lanes[l].Model; m != "" {
		return m
	}
	return def
}

// Effort is the effort level for l: the repo's, else def.
func (s Settings) Effort(l lane.Lane, def string) string {
	return cmp.Or(s.Lanes[l].Effort, def)
}

// Deadline is the time limit for l: the repo's, else def, never above
// runner.MaxDeadline.
func (s Settings) Deadline(l lane.Lane, def time.Duration) time.Duration {
	d := s.Lanes[l].Timeout
	if d <= 0 {
		d = def
	}
	if d <= 0 {
		d = runner.DefaultDeadline
	}
	return min(d, runner.MaxDeadline)
}

type fileJSON struct {
	Lanes      map[string]laneJSON `json:"lanes"`
	AgentImage string              `json:"agentImage"`
}

type laneJSON struct {
	Model   string `json:"model"`
	Effort  string `json:"effort"`
	Timeout string `json:"timeout"`
	Prompt  string `json:"prompt"`
}

var (
	modelRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\[\]-]*$`)
	imageRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:-]*@sha256:[0-9a-f]{64}$`)
)

// efforts are the levels `claude --effort` takes.
var efforts = []string{"low", "medium", "high", "xhigh", "max"}

// laneKeys are the only lanes the file may configure; lanes stay built in.
var laneKeys = map[string]lane.Lane{"refining": lane.Refining, "planning": lane.Planning, "building": lane.Building}

// Parse reads the contents of orthanc.yaml. An empty file is the defaults.
// Unknown fields and invalid values are errors.
func Parse(data []byte) (Settings, error) {
	var s Settings
	if len(bytes.TrimSpace(data)) == 0 {
		return s, nil
	}
	var f fileJSON
	if err := yaml.UnmarshalStrict(data, &f); err != nil {
		return Settings{}, fmt.Errorf("%s: %w", Path, err)
	}
	for key, lj := range f.Lanes {
		l, ok := laneKeys[key]
		if !ok {
			return Settings{}, fmt.Errorf("%s: lanes.%s: only refining, planning and building can be configured", Path, key)
		}
		ls := LaneSettings{Model: lj.Model, Effort: lj.Effort, Prompt: lj.Prompt}
		if lj.Model != "" && !modelRE.MatchString(lj.Model) {
			return Settings{}, fmt.Errorf("%s: lanes.%s.model %q: use letters, digits and . _ [ ] - only", Path, key, lj.Model)
		}
		if lj.Effort != "" && !slices.Contains(efforts, lj.Effort) {
			return Settings{}, fmt.Errorf("%s: lanes.%s.effort %q: want one of %s", Path, key, lj.Effort, strings.Join(efforts, ", "))
		}
		if lj.Timeout != "" {
			d, err := time.ParseDuration(lj.Timeout)
			if err != nil || d <= 0 {
				return Settings{}, fmt.Errorf("%s: lanes.%s.timeout %q: want a positive duration such as 30m", Path, key, lj.Timeout)
			}
			ls.Timeout = min(d, runner.MaxDeadline)
		}
		if lj.Prompt != "" && !cleanRelative(lj.Prompt) {
			return Settings{}, fmt.Errorf("%s: lanes.%s.prompt %q: want a relative path inside the repo", Path, key, lj.Prompt)
		}
		if s.Lanes == nil {
			s.Lanes = map[lane.Lane]LaneSettings{}
		}
		s.Lanes[l] = ls
	}
	if f.AgentImage != "" && !imageRE.MatchString(f.AgentImage) {
		return Settings{}, fmt.Errorf("%s: agentImage %q: pin the image by digest, name@sha256:<64 hex digits>", Path, f.AgentImage)
	}
	s.AgentImage = f.AgentImage
	return s, nil
}

// cleanRelative reports whether p is a normalised path below the repo root.
func cleanRelative(p string) bool {
	return p == path.Clean(p) && p != "." && !path.IsAbs(p) && p != ".." &&
		!strings.HasPrefix(p, "../") && !strings.Contains(p, `\`)
}
