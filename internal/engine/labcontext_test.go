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

const leftOutPage = "orthanc/retros/2026-12-01-7.md"

func TestRetrosLeftOutAreLoggedOncePerCommit(t *testing.T) {
	l := withAgents()
	l.LeftOut = []string{leftOutPage, "orthanc/retros/2026-11-30-3.md"}
	w, f := labWorld(t, l)
	w.at(lane.Ready, "petebeegle")
	warnings := func() int { return strings.Count(w.log.String(), "level=WARN") }
	w.poll()
	w.poll()
	if len(w.runs.launched) != 1 {
		t.Errorf("launched %d: pages left out must not hold back the run", len(w.runs.launched))
	}
	if warnings() != 1 {
		t.Errorf("logged %d warnings over two polls of one commit:\n%s", warnings(), w.log)
	}
	for _, want := range []string{leftOutPage, "orthanc/retros/2026-11-30-3.md", "sha=c1", "count=2"} {
		if !strings.Contains(w.log.String(), want) {
			t.Errorf("the log lacks %q:\n%s", want, w.log)
		}
	}
	f.loaded.SHA = "c2"
	w.poll()
	if warnings() != 2 {
		t.Errorf("logged %d warnings after a new commit, want 2:\n%s", warnings(), w.log)
	}
}

func TestNothingIsLoggedWhenNoRetroIsLeftOut(t *testing.T) {
	w, _ := labWorld(t, withAgents())
	w.at(lane.Ready, "petebeegle")
	w.poll()
	if strings.Contains(w.log.String(), "level=WARN") {
		t.Errorf("log:\n%s", w.log)
	}
}

func TestThePromptSaysWhenRetrosWereLeftOut(t *testing.T) {
	const line = " Some older retro pages were left out of it for size: if a page it links to is missing, carry on without it."
	for _, l := range []lane.Lane{lane.Refining, lane.Planning, lane.Building} {
		t.Run(string(l), func(t *testing.T) {
			prompt := func(leftOut ...string) string {
				loaded := withAgents()
				loaded.LeftOut = leftOut
				w, _ := labWorld(t, loaded)
				w.at(l, "petebeegle")
				w.poll()
				if len(w.runs.launched) != 1 {
					t.Fatalf("launched %d", len(w.runs.launched))
				}
				return w.runs.launched[0].Prompt
			}
			without, with := prompt(), prompt(leftOutPage)
			if strings.Contains(without, "retro pages") {
				t.Errorf("nothing was left out, but the prompt says so:\n%s", without)
			}
			if strings.Count(with, line) != 1 {
				t.Errorf("the prompt lacks %q:\n%s", line, with)
			}
			if strings.Replace(with, line, "", 1) != without {
				t.Errorf("the prompts differ by more than the line:\n%s", with)
			}
		})
	}
}
