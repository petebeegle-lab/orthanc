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
	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/controller"
	"github.com/petebeegle-lab/orthanc/internal/engine"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/labcontext"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// fakeTranscripts is an in-memory transcript store. It notes which runs still
// had a Job when they were saved.
type fakeTranscripts struct {
	runs     *fakeRuns
	kept     []runner.Transcript // for board 1
	board2   []runner.Transcript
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
	switch {
	case owner == "petebeegle-lab" && project == 1:
		return slices.Clone(f.kept), f.listErr
	case owner == "petebeegle-lab" && project == 2:
		return slices.Clone(f.board2), f.listErr
	}
	return nil, fmt.Errorf("listed %s#%d, want this board's", owner, project)
}

func (f *fakeTranscripts) Delete(_ context.Context, tr runner.Transcript) error {
	f.deletes++
	if f.delErr != nil {
		return f.delErr
	}
	return f.runs.faults.do(func() {
		same := func(k runner.Transcript) bool { return k == tr }
		f.kept, f.board2 = slices.DeleteFunc(f.kept, same), slices.DeleteFunc(f.board2, same)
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

func TestEveryRunIsSavedBeforeItsJobIsHandledOrDeleted(t *testing.T) {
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
			if gone := slices.Concat(w.runs.retired, w.runs.deleted); !slices.Equal(gone, []string{"run1"}) {
				t.Fatalf("retired or deleted %v, want run1", gone)
			}
			if strings.Join(f.attempts, ",") != "run1" || len(f.lost) != 0 || f.projects[0] != 1 {
				t.Errorf("saves = %v for boards %v, %v of them after the run was gone; want run1 once, before it", f.attempts, f.projects, f.lost)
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
	if len(w.gh.created) != 1 || w.card.Lane != string(lane.PRReview) || len(w.runs.retired) != 1 {
		t.Errorf("PRs %d, lane %s, retired %v: the card must go on", len(w.gh.created), w.card.Lane, w.runs.retired)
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
	if len(w.runs.retired) != 0 || len(w.runs.launched) != 1 {
		t.Fatalf("retired %v, launched %d: the retry must wait", w.runs.retired, len(w.runs.launched))
	}
	if len(f.attempts) != 2 || f.names() != "run1" {
		t.Errorf("attempts = %v, kept %q; want one failure, one save, then none", f.attempts, f.names())
	}
}

// polls polls n times without a change.
func (w *world) polls(n int) {
	w.t.Helper()
	for range n {
		w.poll()
	}
}

// read is a poll in which board project returned only cards.
func (w *world) read(project int, cards ...gh.Card) {
	w.t.Helper()
	board := w.board
	board.Cards = cards
	var views []controller.View
	for _, c := range cards {
		views = append(views, controller.View{Card: c, MoveTrusted: true})
	}
	w.eng.Observe(context.Background(), config.Board{Owner: "petebeegle-lab", Project: project, Repos: []string{"orthanc"}}, board, views)
}

// done is everything orthanc has done to GitHub and the Jobs.
func (w *world) done() string {
	comments := 0
	for _, cs := range w.gh.comments {
		comments += len(cs)
	}
	return fmt.Sprintf("moves %d, comments %d, PRs %d, launches %d, cancels %d, retires %d, holds %d",
		len(w.gh.moves), comments, len(w.gh.created), len(w.runs.launched), len(w.runs.deleted), len(w.runs.retired), len(w.runs.holds))
}

// leavingWorld has two cards on the board, and transcripts of them and of two
// cards that are not on it.
func leavingWorld(t *testing.T) (*world, *fakeTranscripts) {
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

const allFour = "here,other-repo,gone,gone-too"

func TestOneWrongBoardReadChangesNothing(t *testing.T) {
	limited := &agentrun.Outcome{UsageLimit: true}
	for name, tc := range map[string]struct {
		end  func(w *world) // from a running Building run
		next string         // what the poll after the wrong read has done in all
	}{
		"running":     {func(*world) {}, "moves 0, comments 1, PRs 0, launches 1, cancels 0, retires 0, holds 0"},
		"finished":    {func(w *world) { w.runs.finish("run1", outcome(agentrun.Summary, "Done.", true)) }, "moves 1, comments 1, PRs 1, launches 1, cancels 0, retires 1, holds 0"},
		"failed":      {func(w *world) { w.runs.finish("run1", nil) }, "moves 0, comments 3, PRs 0, launches 2, cancels 0, retires 1, holds 0"},
		"usage limit": {func(w *world) { w.runs.finish("run1", limited) }, "moves 0, comments 2, PRs 0, launches 1, cancels 0, retires 0, holds 1"},
	} {
		for _, short := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, some cards %t", name, short), func(t *testing.T) {
				w, f := transcriptWorld(t)
				other := w.card
				other.ItemID, other.Issue.Number, other.Lane = "I8", 8, string(lane.PRReview)
				w.board.Cards = append(w.board.Cards, other)
				f.kept = []runner.Transcript{transcript(repo, 7, "seven"), transcript(repo, 8, "eight")}
				w.at(lane.Building, "petebeegle")
				w.poll()
				tc.end(w)
				before := w.done()

				if short {
					w.read(1, other)
				} else {
					w.read(1)
				}
				if got := w.done(); got != before {
					t.Errorf("the wrong read led to %s, want %s as before it", got, before)
				}
				if f.names() != "seven,eight" {
					t.Errorf("kept %q after the wrong read, want every transcript", f.names())
				}

				w.poll()
				if got := w.done(); got != tc.next {
					t.Errorf("after the next good read: %s, want %s", got, tc.next)
				}
				w.poll()
				if got := w.done(); got != tc.next {
					t.Errorf("one poll later: %s, want it unchanged from %s", got, tc.next)
				}
				if !strings.HasPrefix(f.names(), "seven,eight") {
					t.Errorf("kept %q, want every transcript", f.names())
				}
			})
		}
	}
}

func TestTranscriptsGoWhenTheirCardLeavesTheBoard(t *testing.T) {
	t.Run("missing cards", func(t *testing.T) {
		w, f := leavingWorld(t)
		w.polls(79)
		if f.names() != allFour || f.deletes != 0 {
			t.Fatalf("kept %q after 79 reads, want all four", f.names())
		}
		w.poll()
		if f.names() != "here,other-repo" {
			t.Errorf("kept %q after 80 reads, want only the cards still on the board", f.names())
		}
	})
	t.Run("an emptied board", func(t *testing.T) {
		w, f := leavingWorld(t)
		for range 80 {
			w.read(1)
		}
		if f.names() != "" {
			t.Errorf("kept %q, want none", f.names())
		}
	})
	t.Run("a card orthanc can't see", func(t *testing.T) {
		w, f := leavingWorld(t)
		w.board.Unreadable = 1
		w.polls(100)
		if f.deletes != 0 {
			t.Errorf("deleted %d transcripts that may belong to the unseen card", f.deletes)
		}
	})
	t.Run("a board read with items missing", func(t *testing.T) {
		w, f := leavingWorld(t)
		w.board.Incomplete = true
		w.polls(100)
		if f.deletes != 0 || !strings.Contains(w.log.String(), "not cleaned up") {
			t.Errorf("deleted %d transcripts that may belong to a missed card, want none and a log line", f.deletes)
		}
	})
	t.Run("a delete that fails", func(t *testing.T) {
		w, f := leavingWorld(t)
		f.delErr = errors.New("api down")
		w.polls(80)
		if f.deletes != 1 || !strings.Contains(w.log.String(), "api down") {
			t.Fatalf("tried %d deletes, want it to stop at the first failure and log it", f.deletes)
		}
		f.delErr = nil
		w.poll()
		if f.names() != "here,other-repo" {
			t.Errorf("kept %q, want the next poll to delete both", f.names())
		}
	})
	t.Run("a list that fails", func(t *testing.T) {
		w, f := leavingWorld(t)
		f.listErr = errors.New("api down")
		w.polls(100)
		if f.deletes != 0 || !strings.Contains(w.log.String(), "api down") {
			t.Errorf("deleted %d after a failed list", f.deletes)
		}
	})
}

// A poll that can't be used for cleanup, whatever cards it shows.
var unusable = map[string]func(w *world, f *fakeTranscripts, on bool){
	"unreadable": func(w *world, _ *fakeTranscripts, on bool) {
		w.board.Unreadable = 0
		if on {
			w.board.Unreadable = 1
		}
	},
	"incomplete": func(w *world, _ *fakeTranscripts, on bool) { w.board.Incomplete = on },
	"no list": func(_ *world, f *fakeTranscripts, on bool) {
		f.listErr = nil
		if on {
			f.listErr = errors.New("api down")
		}
	},
}

func TestSeeingACardStartsItsCountAgain(t *testing.T) {
	reads := map[string]func(w *world, f *fakeTranscripts, on bool){"usable": func(*world, *fakeTranscripts, bool) {}}
	for name, set := range unusable {
		reads[name] = set
	}
	for name, set := range reads {
		t.Run(name, func(t *testing.T) {
			w, f := leavingWorld(t)
			back := w.card
			back.Issue.Number, back.Lane = 9, string(lane.Backlog)
			w.polls(79)
			set(w, f, true)
			w.read(1, append(slices.Clone(w.board.Cards), back)...)
			set(w, f, false)
			w.polls(79)
			if f.names() != "here,other-repo,gone-too" {
				t.Fatalf("kept %q, want card 9's kept and card 8's deleted", f.names())
			}
			w.poll()
			if f.names() != "here,other-repo" {
				t.Errorf("kept %q after 80 reads without card 9", f.names())
			}
		})
	}
}

func TestAnUnusableReadNeitherCountsNorStartsAgain(t *testing.T) {
	for name, set := range unusable {
		t.Run(name, func(t *testing.T) {
			w, f := leavingWorld(t)
			w.polls(40)
			set(w, f, true)
			w.polls(50)
			set(w, f, false)
			w.polls(39)
			if f.names() != allFour {
				t.Fatalf("kept %q after 79 usable reads, want all four", f.names())
			}
			w.poll()
			if f.names() != "here,other-repo" {
				t.Errorf("kept %q after 80 usable reads", f.names())
			}
		})
	}
}

func TestARestartStartsTheCountAgain(t *testing.T) {
	w, f := leavingWorld(t)
	w.polls(79)
	old := w.eng
	w.eng = &engine.Engine{GitHub: old.GitHub, Runs: old.Runs, Trust: old.Trust, Self: old.Self, Log: old.Log, Transcripts: f}
	w.polls(79)
	if f.names() != allFour {
		t.Fatalf("kept %q, want all four until 80 reads after the restart", f.names())
	}
	w.poll()
	if f.names() != "here,other-repo" {
		t.Errorf("kept %q after 80 reads", f.names())
	}
}

// One Engine serves every board of an owner, in turn.
func TestEachBoardCountsItsOwnReads(t *testing.T) {
	w, f := leavingWorld(t)
	f.board2 = []runner.Transcript{transcript("petebeegle-lab/second", 3, "second")}
	for range 79 {
		w.poll()
		w.read(2)
	}
	if f.names() != allFour || len(f.board2) != 1 {
		t.Fatalf("kept %q and %v after 79 reads of each board, want all", f.names(), f.board2)
	}
	w.poll()
	if f.names() != "here,other-repo" || len(f.board2) != 1 {
		t.Errorf("kept %q and %v after board 1's 80th read, want only its missing cards' gone", f.names(), f.board2)
	}
	w.read(2)
	if len(f.board2) != 0 {
		t.Errorf("kept %v after board 2's 80th read", f.board2)
	}
}

func TestMissingCardsAreLoggedOnce(t *testing.T) {
	w, _ := leavingWorld(t)
	w.polls(5)
	const line = `msg="transcripts' cards are missing from the board`
	if n := strings.Count(w.log.String(), line); n != 1 {
		t.Fatalf("logged %d times in 5 polls, want once:\n%s", n, w.log)
	}
	_, rest, _ := strings.Cut(w.log.String(), line)
	if got, _, _ := strings.Cut(rest, "\n"); !strings.Contains(got, "transcripts=2") || !strings.Contains(got, "cards=2") {
		t.Errorf("logged %q, want 2 transcripts and a read of 2 cards", got)
	}
}
