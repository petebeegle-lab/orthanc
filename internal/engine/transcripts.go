package engine

import (
	"context"
	"log/slog"

	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/gh"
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
	project int
	done    map[string]bool     // runs saved earlier, or tried in this poll
	listed  bool                // whether saved could be read
	saved   []runner.Transcript // what the board had when the poll began
}

// newSaver starts a poll's saving, and deletes the transcripts whose card has
// left the board. It returns nil when transcripts are off.
func (e *Engine) newSaver(ctx context.Context, b config.Board, board gh.Board) *saver {
	if e.Transcripts == nil {
		return nil
	}
	s := &saver{store: e.Transcripts, log: e.Log, project: b.Project, done: map[string]bool{}}
	saved, err := e.Transcripts.List(ctx, b.Owner, b.Project)
	if err != nil {
		e.Log.ErrorContext(ctx, "list transcripts; none are cleaned up this poll", "err", err)
		return s
	}
	s.listed, s.saved = true, saved
	for _, t := range saved {
		s.done[t.Run] = true
	}
	e.cleanTranscripts(ctx, board, saved)
	return s
}

// cleanTranscripts deletes the transcripts of cards that are not on the board.
func (e *Engine) cleanTranscripts(ctx context.Context, board gh.Board, saved []runner.Transcript) {
	if board.Unreadable > 0 {
		e.Log.DebugContext(ctx, "transcripts are not cleaned up: some cards can't be read", "cards", board.Unreadable)
		return // lost access would look like removed cards
	}
	if board.Incomplete {
		e.Log.InfoContext(ctx, "transcripts are not cleaned up this poll: the board changed while it was read")
		return // a card that was missed would look like a removed one
	}
	onBoard := map[string]bool{}
	for _, c := range board.Cards {
		onBoard[key(c.Issue.Repo, c.Issue.Number)] = true
	}
	for _, t := range saved {
		if onBoard[key(t.Repo, t.Issue)] {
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
