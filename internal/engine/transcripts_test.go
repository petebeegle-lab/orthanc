package engine_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/labcontext"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// fakeTranscripts is an in-memory transcript store. It notes which runs still
// had a Job when they were saved.
type fakeTranscripts struct {
	runs     *fakeRuns
	kept     []runner.Transcript
	attempts []string
	lost     []string // saved after their Job was gone
	projects []int
	saveErr  error
	listErr  error
	delErr   error
	deletes  int
}

func (f *fakeTranscripts) Save(_ context.Context, run runner.State, project int) error {
	f.attempts = append(f.attempts, run.ID)
	f.projects = append(f.projects, project)
	if _, ok := f.runs.states[run.ID]; !ok {
		f.lost = append(f.lost, run.ID)
	}
	if f.saveErr != nil {
		return f.saveErr
	}
	f.kept = append(f.kept, transcript(run.Repo, run.Issue, run.ID))
	return nil
}

func (f *fakeTranscripts) List(_ context.Context, owner string, project int) ([]runner.Transcript, error) {
	if owner != "petebeegle-lab" || project != 1 {
		return nil, fmt.Errorf("listed %s#%d, want this board's", owner, project)
	}
	return slices.Clone(f.kept), f.listErr
}

func (f *fakeTranscripts) Delete(_ context.Context, tr runner.Transcript) error {
	f.deletes++
	if f.delErr != nil {
		return f.delErr
	}
	return f.runs.faults.do(func() {
		f.kept = slices.DeleteFunc(f.kept, func(k runner.Transcript) bool { return k == tr })
	})
}

func (f *fakeTranscripts) names() string {
	var out []string
	for _, k := range f.kept {
		out = append(out, k.Name)
	}
	return strings.Join(out, ",")
}

func transcript(repo string, issue int, run string) runner.Transcript {
	return runner.Transcript{Name: run, Repo: repo, Issue: issue, Run: run}
}

func transcriptWorld(t *testing.T) (*world, *fakeTranscripts) {
	w := newWorld(t)
	f := &fakeTranscripts{runs: w.runs}
	w.eng.Transcripts = f
	w.board.Cards = []gh.Card{w.card}
	return w, f
}

func TestEveryRunIsSavedBeforeItsJobIsDeleted(t *testing.T) {
	limited := &agentrun.Outcome{UsageLimit: true}
	for name, tc := range map[string]struct {
		end func(w *world) // from a running Building run
	}{
		"finished":  {func(w *world) { w.runs.finish("run1", outcome(agentrun.Summary, "Done.", true)) }},
		"retried":   {func(w *world) { w.runs.finish("run1", nil) }},
		"timed out": {func(w *world) { w.runs.finish("run1", nil); w.runs.states["run1"].TimedOut = true }},
		"late": {func(w *world) {
			w.runs.finish("run1", outcome(agentrun.Summary, "Done.", true))
			w.at(lane.Blocked, "petebeegle")
		}},
		"held, then moved": {func(w *world) { w.runs.finish("run1", limited); w.at(lane.Blocked, "petebeegle") }},
		"held, then relaunched": {func(w *world) {
			w.runs.finish("run1", limited)
			past := time.Now().Add(-time.Minute)
			w.runs.states["run1"].RetryAt = &past
		}},
		"cancelled":            {func(w *world) { w.at(lane.Blocked, "petebeegle") }},
		"closed while running": {func(w *world) { w.card.Issue.State = "CLOSED" }},
		"closed when finished": {func(w *world) {
			w.runs.finish("run1", outcome(agentrun.Summary, "Done.", true))
			w.card.Issue.State = "CLOSED"
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w, f := transcriptWorld(t)
			w.at(lane.Building, "petebeegle")
			w.poll()
			if len(f.attempts) != 0 {
				t.Fatalf("saved a run that is still going")
			}
			tc.end(w)
			w.poll()
			if strings.Join(w.runs.deleted, ",") != "run1" {
				t.Fatalf("deleted %v, want run1", w.runs.deleted)
			}
			if strings.Join(f.attempts, ",") != "run1" || len(f.lost) != 0 || f.projects[0] != 1 {
				t.Errorf("saves = %v for boards %v, %v of them after the delete; want run1 once, before it", f.attempts, f.projects, f.lost)
			}
		})
	}
}

func TestAFailedSaveDoesNotHoldUpTheCard(t *testing.T) {
	w, f := transcriptWorld(t)
	f.saveErr = errors.New("quota")
	w.at(lane.Building, "petebeegle")
	w.poll()
	w.runs.finish("run1", outcome(agentrun.Summary, "Done.", true))
	w.poll()
	if len(w.gh.created) != 1 || w.card.Lane != string(lane.PRReview) || len(w.runs.deleted) != 1 {
		t.Errorf("PRs %d, lane %s, deleted %v: the card must go on", len(w.gh.created), w.card.Lane, w.runs.deleted)
	}
	if len(f.attempts) != 1 || !strings.Contains(w.log.String(), "quota") {
		t.Errorf("tried %d times in one poll, want once and logged:\n%s", len(f.attempts), w.log)
	}
}

func TestARunWaitingToRetryIsSavedOnceEvenWithoutTheLabContext(t *testing.T) {
	w, f := transcriptWorld(t)
	w.at(lane.Building, "petebeegle")
	w.poll()
	w.eng.Lab = &fakeLab{loaded: labcontext.Loaded{}, err: errors.New("unreadable")}
	w.runs.finish("run1", nil)
	f.saveErr = errors.New("quota")
	w.poll()
	f.saveErr = nil
	w.poll()
	w.poll()
	if len(w.runs.deleted) != 0 || len(w.runs.launched) != 1 {
		t.Fatalf("deleted %v, launched %d: the retry must wait", w.runs.deleted, len(w.runs.launched))
	}
	if len(f.attempts) != 2 || f.names() != "run1" {
		t.Errorf("attempts = %v, kept %q; want one failure, one save, then none", f.attempts, f.names())
	}
}

func TestTranscriptsGoWhenTheirCardLeavesTheBoard(t *testing.T) {
	setup := func(t *testing.T) (*world, *fakeTranscripts) {
		w, f := transcriptWorld(t)
		w.at(lane.PRReview, "petebeegle")
		other := w.card
		other.Issue.Number, other.Issue.Repo = 8, "petebeegle-lab/other"
		w.board.Cards = []gh.Card{w.card, other}
		f.kept = []runner.Transcript{
			transcript(strings.ToUpper(repo), 7, "here"), transcript("petebeegle-lab/other", 8, "other-repo"), transcript(repo, 8, "gone"), transcript(repo, 9, "gone-too"),
		}
		return w, f
	}
	t.Run("missing cards", func(t *testing.T) {
		w, f := setup(t)
		w.poll()
		if f.names() != "here,other-repo" {
			t.Errorf("kept %q, want only the cards still on the board", f.names())
		}
	})
	t.Run("a card orthanc can't see", func(t *testing.T) {
		w, f := setup(t)
		w.board.Unreadable = 1
		w.poll()
		if f.deletes != 0 {
			t.Errorf("deleted %d transcripts that may belong to the unseen card", f.deletes)
		}
	})
	t.Run("a board read with items missing", func(t *testing.T) {
		w, f := setup(t)
		w.board.Incomplete = true
		w.poll()
		if f.deletes != 0 || !strings.Contains(w.log.String(), "not cleaned up") {
			t.Errorf("deleted %d transcripts that may belong to a missed card, want none and a log line:\n%s", f.deletes, w.log)
		}
	})
	t.Run("a delete that fails", func(t *testing.T) {
		w, f := setup(t)
		f.delErr = errors.New("api down")
		w.poll()
		if f.deletes != 1 || !strings.Contains(w.log.String(), "api down") {
			t.Errorf("tried %d deletes, want it to stop at the first failure and log it", f.deletes)
		}
	})
	t.Run("a list that fails", func(t *testing.T) {
		w, f := setup(t)
		f.listErr = errors.New("api down")
		w.poll()
		if f.deletes != 0 || !strings.Contains(w.log.String(), "api down") {
			t.Errorf("deleted %d after a failed list", f.deletes)
		}
	})
}
