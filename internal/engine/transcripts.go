package engine

import (
	"context"
	"fmt"
	"log/slog"
	"maps"

	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// Transcripts keeps runs' transcripts after their Jobs are gone. See
// docs/decisions.md, "Transcripts are kept in the cluster for the retro".
type Transcripts interface {
	// Save stores run's transcript for a card on the board numbered project. It
	// limits its own time, and saving twice keeps the first copy.
	Save(ctx context.Context, run runner.State, project int) error
	// List returns what is saved for one board, without the contents.
	List(ctx context.Context, owner string, project int) ([]runner.Transcript, error)
	Delete(ctx context.Context, t runner.Transcript) error
}

// saver saves transcripts during one poll of one board. Its done set only
// saves work: it starts from what the cluster holds, so nothing is lost with
// it. A nil saver saves nothing.
type saver struct {
	store   Transcripts
	log     *slog.Logger
	board   string // owner#project, the key of what the Engine counts
	project int
	done    map[string]bool     // runs saved earlier, or tried in this poll
	listed  bool                // whether saved could be read
	saved   []runner.Transcript // what the board had when the poll began
}

// newSaver starts a poll's saving, and deletes the transcripts whose card left
// the board long enough ago. It returns nil when transcripts are off.
func (e *Engine) newSaver(ctx context.Context, b config.Board, board gh.Board) *saver {
	if e.Transcripts == nil {
		return nil
	}
	name := fmt.Sprintf("%s#%d", b.Owner, b.Project)
	onBoard := map[string]bool{}
	for _, c := range board.Cards {
		k := key(c.Issue.Repo, c.Issue.Number)
		onBoard[k] = true
		// Here and not in startRetro, which a poll with no free slot skips. A card
		// that this read lacks keeps its count: the read may be the wrong answer.
		if c.Lane != string(lane.Done) {
			delete(e.unmerged[name], k)
		}
	}
	// Before anything can end the cleanup: a card that was seen is there, however
	// little else the read is good for.
	maps.DeleteFunc(e.missing[name], func(_ string, a absence) bool { return onBoard[a.card] })
	s := &saver{store: e.Transcripts, log: e.Log, board: name, project: b.Project, done: map[string]bool{}}
	saved, err := e.Transcripts.List(ctx, b.Owner, b.Project)
	if err != nil {
		e.Log.ErrorContext(ctx, "list transcripts; none are cleaned up this poll", "err", err)
		return s
	}
	s.listed, s.saved = true, saved
	for _, t := range saved {
		s.done[t.Run] = true
	}
	e.cleanTranscripts(ctx, name, board, saved, onBoard)
	return s
}

// goneAfter is how many answers in a row must agree before a card's transcripts
// are deleted: usable reads of its board that lack it, or lookups that find it no
// merged and no open pull request. That is about an hour at the default poll
// interval. One answer isn't enough: GitHub has returned an empty board between
// two full ones.
const goneAfter = 80

// absence is a saved transcript whose card is missing from its board.
type absence struct {
	card  string // its key
	reads int    // usable reads in a row that lacked it
}

// cleanTranscripts deletes the transcripts of cards that goneAfter usable reads
// in a row have lacked. The
// caller has already dropped the counts of the cards onBoard.
func (e *Engine) cleanTranscripts(ctx context.Context, name string, board gh.Board, saved []runner.Transcript, onBoard map[string]bool) {
	if board.Unreadable > 0 {
		e.Log.DebugContext(ctx, "transcripts are not cleaned up: some cards can't be read", "cards", board.Unreadable)
		return // lost access would look like removed cards
	}
	if board.Incomplete {
		e.Log.InfoContext(ctx, "transcripts are not cleaned up this poll: the board changed while it was read")
		return // a card that was missed would look like a removed one
	}
	// Counted in full before any delete, because a failed one ends the poll's
	// deletes. Building the map anew drops the transcripts that are gone.
	missing := map[string]absence{}
	first := 0
	for _, t := range saved {
		card := key(t.Repo, t.Issue)
		if onBoard[card] {
			continue
		}
		reads := e.missing[name][t.Name].reads + 1
		if reads == 1 {
			first++
		}
		missing[t.Name] = absence{card: card, reads: reads}
	}
	if e.missing == nil {
		e.missing = map[string]map[string]absence{}
	}
	e.missing[name] = missing
	if first > 0 {
		e.Log.InfoContext(ctx, "transcripts' cards are missing from the board; they are deleted if the cards stay away",
			"board", name, "transcripts", first, "cards", len(board.Cards), "reads", goneAfter)
	}
	for _, t := range saved {
		if missing[t.Name].reads < goneAfter {
			continue
		}
		if err := e.Transcripts.Delete(ctx, t); err != nil {
			// Stop here: with the API down, each delete would wait out its limit.
			e.Log.ErrorContext(ctx, "delete a transcript; will retry next poll", "transcript", t.Name, "err", err)
			return
		}
		e.Log.InfoContext(ctx, "deleted a transcript: its card left the board", "transcript", t.Name)
	}
}

// save stores run's transcript unless it is saved already or this poll has
// tried. A failure is only logged: a transcript never holds up a card.
func (s *saver) save(ctx context.Context, run *runner.State) {
	if s == nil || run == nil || s.done[run.ID] {
		return
	}
	s.done[run.ID] = true
	if err := s.store.Save(ctx, *run, s.project); err != nil {
		s.log.ErrorContext(ctx, "save the transcript", "issue", run.Issue, "run", run.ID, "err", err)
	}
}
