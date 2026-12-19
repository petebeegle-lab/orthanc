// Package controller is orthanc's polling loop. Each cycle it reads every
// configured board, works out which moves and comments came from trusted
// people, and hands the result to an Observer. The lane engine (#5) is the
// Observer that acts; until then a logging Observer reports what it sees.
package controller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/setup"
	"github.com/petebeegle-lab/orthanc/internal/trust"
)

// GitHub is what the controller reads from GitHub.
type GitHub interface {
	ReadBoard(ctx context.Context, owner string, number int) (gh.Board, error)
	Labels(ctx context.Context, repo string) ([]gh.Label, error)
}

// View is a card with the trust decisions already made.
type View struct {
	Card gh.Card
	// MoveTrusted is true when an allowlisted person made the card's latest
	// Status change on this board. A card with no recorded move is not
	// trusted.
	MoveTrusted bool
	// LastCommentTrusted is true when an allowlisted person wrote the
	// issue's latest comment.
	LastCommentTrusted bool
}

// Observer receives each board's cards after every poll.
type Observer interface {
	Observe(ctx context.Context, b config.Board, board gh.Board, views []View)
}

// ObserverFunc adapts a function to Observer.
type ObserverFunc func(ctx context.Context, b config.Board, board gh.Board, views []View)

// Observe calls f.
func (f ObserverFunc) Observe(ctx context.Context, b config.Board, board gh.Board, views []View) {
	f(ctx, b, board, views)
}

// Controller polls the boards.
type Controller struct {
	Boards   []config.Board
	GitHub   GitHub
	Trust    trust.Allowlist
	Observer Observer
	Log      *slog.Logger
	Interval time.Duration
}

// Run checks every board, then polls until ctx is done. It returns the check's
// error without polling if a board is not ready, so a broken board shows up as
// a failing pod rather than as silence.
func (c *Controller) Run(ctx context.Context) error {
	if err := c.Check(ctx); err != nil {
		return err
	}
	t := time.NewTicker(c.Interval)
	defer t.Stop()
	for {
		if err := c.PollOnce(ctx); err != nil {
			c.Log.Error("poll failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// Check confirms that every board has the lanes and labels orthanc needs. It
// only reads; `orthanc setup` makes the changes.
func (c *Controller) Check(ctx context.Context) error {
	var errs []error
	for _, b := range c.Boards {
		board, err := c.GitHub.ReadBoard(ctx, b.Owner, b.Project)
		if err != nil {
			errs = append(errs, fmt.Errorf("board %s: %w", name(b), err))
			continue
		}
		labels, err := c.GitHub.Labels(ctx, b.Owner+"/"+b.Repos[0])
		if err != nil {
			errs = append(errs, fmt.Errorf("board %s: %w", name(b), err))
			continue
		}
		if probs := setup.Compute(board.Status, labels).Problems(); len(probs) > 0 {
			errs = append(errs, fmt.Errorf("board %s is not ready (run `orthanc setup --repo %s/%s --project %d`):\n  - %s",
				name(b), b.Owner, b.Repos[0], b.Project, strings.Join(probs, "\n  - ")))
			continue
		}
		c.Log.Info("board ready", "board", name(b), "title", board.Title)
	}
	return errors.Join(errs...)
}

// PollOnce reads every board once and hands each to the Observer. A board
// that fails to read is skipped this cycle; the error names it.
func (c *Controller) PollOnce(ctx context.Context) error {
	var errs []error
	for _, b := range c.Boards {
		board, err := c.GitHub.ReadBoard(ctx, b.Owner, b.Project)
		if err != nil {
			errs = append(errs, fmt.Errorf("read board %s: %w", name(b), err))
			continue
		}
		repo := b.Owner + "/" + b.Repos[0]
		var views []View
		for _, card := range board.Cards {
			if !strings.EqualFold(card.Issue.Repo, repo) {
				c.Log.Debug("skipping card from another repository", "board", name(b), "repo", card.Issue.Repo, "issue", card.Issue.Number)
				continue
			}
			views = append(views, c.view(card))
		}
		c.Observer.Observe(ctx, b, board, views)
	}
	return errors.Join(errs...)
}

func (c *Controller) view(card gh.Card) View {
	v := View{Card: card}
	if m := card.LastMove; m != nil {
		v.MoveTrusted = c.Trust.Allows(m.Actor)
	}
	if lc := card.Issue.LastComment; lc != nil {
		v.LastCommentTrusted = c.Trust.Allows(lc.Author)
	}
	return v
}

// LogObserver logs a summary of each poll and, at debug level, every card.
type LogObserver struct{ Log *slog.Logger }

// Observe logs the board.
func (o LogObserver) Observe(ctx context.Context, b config.Board, _ gh.Board, views []View) {
	counts := map[string]int{}
	for _, v := range views {
		lane := v.Card.Lane
		if lane == "" {
			lane = "(none)"
		}
		counts[lane]++
		o.Log.DebugContext(ctx, "card", "board", name(b), "issue", v.Card.Issue.Number, "lane", lane,
			"move_trusted", v.MoveTrusted, "last_comment_trusted", v.LastCommentTrusted)
	}
	args := []any{"board", name(b), "cards", len(views)}
	for lane, n := range counts {
		args = append(args, "lane."+lane, n)
	}
	o.Log.InfoContext(ctx, "polled", args...)
}

func name(b config.Board) string { return fmt.Sprintf("%s#%d", b.Owner, b.Project) }
