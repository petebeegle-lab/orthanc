package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// What a card cost is added up from markers on its issue: each run's start
// comment records the run, and how it ended. See docs/decisions.md, "A card's
// total comes from its runs' start comments".

// launchMarker records a run on the comment that says it started. Comments from
// before runs were recorded hold only the ID.
type launchMarker struct {
	ID     string    `json:"id"`
	Lane   lane.Lane `json:"lane,omitempty"`
	Model  string    `json:"model,omitempty"`
	Branch string    `json:"branch,omitempty"`
	Ended  *runEnd   `json:"ended,omitempty"` // nil until the run's end is recorded
}

// runEnd is how a run ended. Its outcome is one of orthanc_runs_total's.
type runEnd struct {
	Outcome string          `json:"outcome"`
	Seconds int64           `json:"seconds"`
	Pushed  bool            `json:"pushed,omitempty"`
	Usage   *agentrun.Usage `json:"usage,omitempty"` // nil when it isn't known
}

// decodeLast reads into v the marker that c ends with, and reports whether it is
// orthanc's and of this kind. Only a comment's last marker is sure to be
// orthanc's own: the agent's text above it can quote one.
func (e *Engine) decodeLast(c gh.Comment, kind string, v any) bool {
	i := strings.LastIndex(c.Body, "<!-- orthanc:")
	if i < 0 || !e.isSelf(c.Author) {
		return false
	}
	ok, err := marker.Decode(c.Body[i:], kind, v)
	return ok && err == nil
}

// recordEnd adds how run ended to its start comment, once. A run without that
// comment gets a new one.
func (e *Engine) recordEnd(ctx context.Context, run *runner.State, cancelled bool) error {
	comments, err := e.GitHub.Comments(ctx, run.Repo, run.Issue)
	if err != nil {
		return err
	}
	m := launchMarker{ID: run.ID, Lane: run.Lane, Model: run.Model, Branch: run.Branch, Ended: e.endOf(run, cancelled)}
	for _, c := range comments {
		var was launchMarker
		if !e.decodeLast(c, "launch", &was) || was.ID != run.ID {
			continue
		}
		if was.Ended != nil {
			return nil
		}
		i := strings.LastIndex(c.Body, "<!-- orthanc:")
		_, below, _ := strings.Cut(c.Body[i:], "-->")
		return e.GitHub.UpdateComment(ctx, run.Repo, c.ID, c.Body[:i]+marker.MustEncode("launch", m)+below)
	}
	_, err = e.GitHub.CreateComment(ctx, run.Repo, run.Issue, fmt.Sprintf(
		"The %s run `%s` ended. The comment from its start is missing, so this one keeps its numbers for the card's total.\n\n%s",
		strings.ToLower(string(run.Lane)), run.ID, marker.MustEncode("launch", m)))
	return err
}

func (e *Engine) endOf(run *runner.State, cancelled bool) *runEnd {
	end := &runEnd{Outcome: endLabel(run, cancelled), Seconds: int64(e.lengthOf(run, cancelled).Round(time.Second).Seconds())}
	if o := run.Outcome; o != nil {
		end.Pushed, end.Usage = o.Pushed, o.Usage
	}
	return end
}
