package engine_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/labcontext"
	"github.com/petebeegle-lab/orthanc/internal/lane"
)

const secretText = "UNIQUE-LAB-SECRET-TEXT"

type fakeLab struct {
	loaded labcontext.Loaded
	err    error
}

func (f *fakeLab) Load(context.Context, string) (labcontext.Loaded, error) { return f.loaded, f.err }

func labWorld(t *testing.T, l labcontext.Loaded) (*world, *fakeLab) {
	w := newWorld(t)
	f := &fakeLab{loaded: l}
	w.eng.Lab = f
	return w, f
}

func withAgents() labcontext.Loaded {
	return labcontext.Loaded{SHA: "c1", Files: []labcontext.File{
		{Path: "lab/AGENTS.md", Data: []byte(secretText)},
		{Path: "skills/a/SKILL.md", Data: []byte("s"), Skill: true, Exec: true},
	}}
}

func TestARunIsGivenTheLabFiles(t *testing.T) {
	w, _ := labWorld(t, withAgents())
	w.at(lane.Ready, "petebeegle")
	w.poll()

	if len(w.runs.launched) != 1 {
		t.Fatalf("launched %d", len(w.runs.launched))
	}
	r := w.runs.launched[0]
	if r.LabSHA != "c1" || len(r.Lab) != 2 || r.Lab[0].Path != "lab/AGENTS.md" || !r.Lab[1].Skill || !r.Lab[1].Exec {
		t.Errorf("LabSHA %q, Lab %+v", r.LabSHA, r.Lab)
	}
	if !strings.Contains(r.Prompt, "/context/lab/AGENTS.md") || !strings.Contains(r.Prompt, "private") {
		t.Errorf("prompt lacks the lab lines:\n%s", r.Prompt)
	}
}

func TestThePromptLeavesOutTheLabLinesWithoutAGENTSmd(t *testing.T) {
	for name, l := range map[string]labcontext.Loaded{
		"off":          {},
		"no AGENTS.md": {SHA: "c1", Files: []labcontext.File{{Path: "lab/README.md", Data: []byte("r")}}},
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := labWorld(t, l)
			if name == "off" {
				w.eng.Lab = nil
			}
			w.at(lane.Ready, "petebeegle")
			w.poll()
			if len(w.runs.launched) != 1 || strings.Contains(w.runs.launched[0].Prompt, "/context/lab") {
				t.Errorf("launched %d, prompt:\n%s", len(w.runs.launched), w.runs.launched[0].Prompt)
			}
		})
	}
}

func TestALabContextThatCannotBeReadHoldsBackLaunches(t *testing.T) {
	w, f := labWorld(t, withAgents())
	f.err = errors.New("over budget")
	w.at(lane.Ready, "petebeegle")
	w.poll()

	if len(w.runs.launched) != 0 || len(w.gh.moves) != 0 {
		t.Errorf("launched %d, moves %v: the card must wait in Ready", len(w.runs.launched), w.gh.moves)
	}
	if !strings.Contains(w.log.String(), "lab context unavailable") || !strings.Contains(w.log.String(), "queued") {
		t.Errorf("log:\n%s", w.log)
	}
	f.err = nil
	w.poll()
	if len(w.runs.launched) != 1 {
		t.Errorf("did not launch once the lab context could be read")
	}
}

func TestTheLabErrorIsLoggedOncePerError(t *testing.T) {
	w, f := labWorld(t, withAgents())
	f.err = errors.New("boom")
	w.at(lane.Ready, "petebeegle")
	w.poll()
	w.poll()
	if n := strings.Count(w.log.String(), "level=ERROR"); n != 1 {
		t.Errorf("logged %d errors over two polls:\n%s", n, w.log)
	}
}

func TestLabFileContentsAreNeverLogged(t *testing.T) {
	w, _ := labWorld(t, withAgents())
	w.at(lane.Ready, "petebeegle")
	w.poll()
	if strings.Contains(w.log.String(), secretText) {
		t.Errorf("the log holds a lab file's content:\n%s", w.log)
	}
}

func TestThePromptSaysThatRetroPagesAreNotGiven(t *testing.T) {
	const line = " Dated retro pages, in `retros/`, are not part of it: if a page links to one, carry on without it."
	for _, l := range []lane.Lane{lane.Refining, lane.Planning, lane.Building} {
		t.Run(string(l), func(t *testing.T) {
			prompt := func(loaded labcontext.Loaded) string {
				w, _ := labWorld(t, loaded)
				w.at(l, "petebeegle")
				w.poll()
				if len(w.runs.launched) != 1 {
					t.Fatalf("launched %d", len(w.runs.launched))
				}
				return w.runs.launched[0].Prompt
			}
			if with := prompt(withAgents()); strings.Count(with, line) != 1 {
				t.Errorf("want the prompt to hold %q once:\n%s", line, with)
			}
			if without := prompt(labcontext.Loaded{}); strings.Contains(strings.ToLower(without), "retro") {
				t.Errorf("there is no lab context, but the prompt mentions retros:\n%s", without)
			}
		})
	}
}
