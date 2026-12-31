package engine_test

import (
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/lane"
)

func TestEveryPromptSaysThatLongOutputIsCut(t *testing.T) {
	const text = "Long command output is cut, and a failed command's is cut to about 10,000 characters. " +
		"Read large files in parts, and send the output of a long check to a file in /tmp, " +
		"so that you can search it without running it again."
	prompts := map[string]func(t *testing.T) string{
		"retro": func(t *testing.T) string {
			w := newRetroWorld(t)
			w.poll()
			w.wantRetros(7)
			return w.runs.launched[0].Prompt
		},
	}
	for _, l := range []lane.Lane{lane.Refining, lane.Planning, lane.Building} {
		prompts[string(l)] = func(t *testing.T) string { return newWorld(t).start(l).Prompt }
	}
	for name, prompt := range prompts {
		t.Run(name, func(t *testing.T) {
			if p := prompt(t); strings.Count(p, text) != 1 {
				t.Errorf("the prompt holds the text %d times, want once:\n%s", strings.Count(p, text), p)
			}
		})
	}
}
