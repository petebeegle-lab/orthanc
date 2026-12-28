package engine_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/repoconfig"
)

var agentLanes = []lane.Lane{lane.Refining, lane.Planning, lane.Building}

// lacksAll reports each of phrases that text holds.
func lacksAll(t *testing.T, text string, phrases ...string) {
	t.Helper()
	for _, p := range phrases {
		if strings.Contains(text, p) {
			t.Errorf("text holds %q:\n%s", p, text)
		}
	}
}

func TestThePromptGivesTheTimeLimitTheJobHas(t *testing.T) {
	for _, l := range agentLanes {
		for name, tc := range map[string]struct {
			repo, engine time.Duration
			limit        time.Duration
			says, stops  string
		}{
			"the default":          {0, 0, 45 * time.Minute, "time limit is 45m,", "stopped 42m after"},
			"the engine's setting": {0, 30 * time.Minute, 30 * time.Minute, "time limit is 30m,", "stopped 27m after"},
			"the repo's file":      {20 * time.Minute, 30 * time.Minute, 20 * time.Minute, "time limit is 20m,", "stopped 17m after"},
			"the cap":              {0, 3 * time.Hour, 50 * time.Minute, "time limit is 50m,", "stopped 47m after"},
			"a very short one":     {4 * time.Minute, 0, 4 * time.Minute, "time limit is 4m,", "stopped 2m after"},
		} {
			t.Run(fmt.Sprintf("%s, %s", l, name), func(t *testing.T) {
				w, _, _ := configWorld(t, repoconfig.Loaded{SHA: "s1", Settings: repoconfig.Settings{
					Lanes: map[lane.Lane]repoconfig.LaneSettings{l: {Timeout: tc.repo}}}})
				w.eng.Timeouts = map[lane.Lane]time.Duration{l: tc.engine}
				w.at(l, "petebeegle")
				w.poll()
				r := w.runs.launched[0]
				if r.Deadline != tc.limit {
					t.Errorf("the run's deadline = %s, want %s", r.Deadline, tc.limit)
				}
				wantAll(t, r.Prompt, tc.says, tc.stops, "$ORTHANC_STOP_AT")
			})
		}
	}
}

func TestThePromptGivesTheCPUs(t *testing.T) {
	for cpus, want := range map[float64]string{1: "You have 1 CPU,", 2: "You have 2 CPUs,", 1.5: "You have 1.5 CPUs,"} {
		for _, l := range agentLanes {
			w := newWorld(t)
			w.eng.CPUs = cpus
			w.at(l, "petebeegle")
			w.poll()
			wantAll(t, w.runs.launched[0].Prompt, want, "two heavy commands at once")
		}
	}
	w := building(t)
	lacksAll(t, w.runs.launched[0].Prompt, "You have 0", "CPU")
}

func TestTheRetroPromptHasNoBudget(t *testing.T) {
	w := newRetroWorld(t)
	w.eng.CPUs = 2
	w.poll()
	w.wantRetros(7)
	lacksAll(t, w.runs.launched[0].Prompt, "time limit is", "CPUs")
}

func TestTheBuildingPromptPacesCommitsAndSlowChecks(t *testing.T) {
	wantAll(t, building(t).runs.launched[0].Prompt,
		"after each working step", "only the tests for what you changed", "once near the end", "only to confirm a fix")
}
