// Package engine is the lane engine: after every poll it compares each card
// with its issue's run, decides what should happen, and does it. It keeps no
// state of its own. The board, the issue and the run's Job are the whole
// truth, so a restarted controller carries on where the last one stopped.
package engine

import (
	"fmt"
	"strings"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// Mover is who made a card's latest move on the board.
type Mover int

// The movers.
const (
	Nobody   Mover = iota // no recorded move
	Human                 // an allowlisted person
	Self                  // orthanc's own App
	Stranger              // anyone else
)

func (m Mover) String() string {
	return [...]string{"nobody", "human", "self", "stranger"}[m]
}

// MoverOf classifies who made move m, which is nil when there is none. self is
// the login of orthanc's App.
func MoverOf(m *gh.Move, self string, allowed func(login string) bool) Mover {
	switch {
	case m == nil || m.Actor.Login == "":
		return Nobody
	case isOrthanc(m.Actor, self):
		return Self
	case allowed(m.Actor.Login):
		return Human
	default:
		return Stranger
	}
}

// isOrthanc reports whether a is orthanc's own App, whose login is self. GitHub
// must call it a bot: a person can have a login like the App's name. GraphQL
// names bots without the "[bot]" suffix that REST uses, so both forms count.
func isOrthanc(a gh.Account, self string) bool {
	return a.Bot && strings.EqualFold(strings.TrimSuffix(a.Login, "[bot]"), strings.TrimSuffix(self, "[bot]"))
}

// Input is everything Decide looks at for one card.
type Input struct {
	Lane   lane.Lane
	Closed bool
	Mover  Mover
	Run    *runner.State // the issue's run, if it has one that isn't handled; nil otherwise
	Now    time.Time     // for a held run's back-off
	// Retried is true when orthanc already retried this lane since the card's
	// last move, so a failure now is the second.
	Retried bool
	// OpenPR is true when the issue's branch already has an open pull request.
	// It is looked up only for a build that pushed nothing.
	OpenPR bool
	// NeverPR is true when that branch has never had a pull request. It is looked
	// up with OpenPR.
	NeverPR bool
	// Split is set when the issue's current plan is a split. It is looked up only
	// for a card in Building with no run.
	Split SplitState
}

// ActionKind is one step the engine takes.
type ActionKind int

// The steps.
const (
	Launch        ActionKind = iota // start a run for Lane
	Move                            // move the card to Lane
	Post                            // write a comment or PR; see PostKind
	CancelRun                       // stop a running Job
	RetireRun                       // mark a finished run as handled; its Job stays a while for its logs
	Hold                            // record that the run hit the usage limit, and when to retry
	CreateTickets                   // create the issues of an approved split
)

// PostKind is what a Post writes.
type PostKind int

// The posts.
const (
	PostPlan            PostKind = iota // create or update the plan comment
	PostQuestion                        // the agent's question
	PostPR                              // open the PR, or comment the summary on the open one
	PostNoChanges                       // a build that committed nothing, with no open PR
	PostFailure                         // why the run failed
	PostLate                            // a result that arrived after the human moved the card
	PostCancelled                       // a run stopped because the card moved
	PostHeld                            // a run on hold for the Claude usage limit
	PostRetry                           // a failed run is being retried once
	PostTimeout                         // a run that hit its time limit, which is not retried
	PostRefinement                      // the proposed issue description
	PostLateHeld                        // a run at the usage limit that pushed, after the human moved the card
	PostUnreadableSplit                 // why an approved split can't be created
)

// Action is one step, with its argument.
type Action struct {
	Kind ActionKind
	Lane lane.Lane
	Post PostKind
}

func (a Action) String() string {
	switch a.Kind {
	case Launch:
		return "launch(" + string(a.Lane) + ")"
	case Move:
		return "move(" + string(a.Lane) + ")"
	case Post:
		return fmt.Sprintf("post(%d)", a.Post)
	case Hold:
		return "hold"
	case CancelRun:
		return "cancel"
	case CreateTickets:
		return "create tickets"
	default:
		return "retire"
	}
}

// Decide returns the steps for one card, in order. Posts come before moves:
// if a move fails, the run's Job is still there, so the next poll repeats the
// post (idempotently) and retries the move. A run is retired last, once its
// result is fully handled.
func Decide(in Input) []Action {
	if in.Closed {
		var out []Action
		if in.Run != nil {
			if in.Run.Done() {
				out = append(out, Action{Kind: RetireRun})
			} else {
				out = append(out, Action{Kind: CancelRun})
			}
		}
		if in.Lane != lane.Done {
			out = append(out, Action{Kind: Move, Lane: lane.Done})
		}
		return out
	}

	if r := in.Run; r != nil {
		if !r.Done() {
			if in.Lane != r.Lane {
				// The human's move wins: stop the run.
				return []Action{{Kind: CancelRun}, {Kind: Post, Post: PostCancelled}}
			}
			return nil
		}
		if r.Outcome != nil && r.Outcome.UsageLimit {
			// On hold for the usage limit: not a failure, so no result to
			// handle. The Job stays as the record until the retry.
			switch {
			case in.Lane != r.Lane && r.RetryAt == nil && r.Outcome.Pushed:
				// The human's move wins, but say where the work is. Once the hold is
				// recorded, its comment has said so.
				return []Action{{Kind: Post, Post: PostLateHeld}, {Kind: RetireRun}}
			case in.Lane != r.Lane:
				return []Action{{Kind: RetireRun}} // the human's move wins
			case r.RetryAt == nil:
				return []Action{{Kind: Post, Post: PostHeld}, {Kind: Hold}}
			case in.Now.Before(*r.RetryAt):
				return nil
			}
			return []Action{{Kind: RetireRun}, {Kind: Launch, Lane: r.Lane}}
		}
		if in.Lane != r.Lane {
			// Moved while the run was finishing: report, don't move.
			return []Action{{Kind: Post, Post: PostLate}, {Kind: RetireRun}}
		}
		if isFailure(r) && !r.TimedOut && !in.Retried {
			// A timeout isn't retried: the retry would get the same limit.
			// Retire before launching, so a lane never has two runs.
			return []Action{{Kind: Post, Post: PostRetry}, {Kind: RetireRun}, {Kind: Launch, Lane: r.Lane}}
		}
		post, to := resultOf(r, in.OpenPR, in.NeverPR)
		return []Action{{Kind: Post, Post: post}, {Kind: Move, Lane: to}, {Kind: RetireRun}}
	}

	switch {
	case in.Lane == lane.Building && in.Split != NoSplit:
		// There is nothing to build here. Only a person's move approves a split.
		switch {
		case in.Mover != Human:
			return nil
		case in.Split == SplitUnreadable:
			return []Action{{Kind: Post, Post: PostUnreadableSplit}, {Kind: Move, Lane: lane.PlanReview}}
		}
		return []Action{{Kind: CreateTickets}, {Kind: Move, Lane: lane.Backlog}}
	case in.Lane == lane.Ready && in.Mover == Human:
		return []Action{{Kind: Move, Lane: lane.Planning}, {Kind: Launch, Lane: lane.Planning}}
	case in.Lane.IsAgent() && (in.Mover == Human || in.Mover == Self):
		return []Action{{Kind: Launch, Lane: in.Lane}}
	}
	return nil
}

// isFailure reports whether a finished run crashed, timed out, or produced no
// result or one of the wrong kind. A question, or a build that committed
// nothing, is not a failure.
func isFailure(r *runner.State) bool {
	o := r.Outcome
	return r.Phase == runner.Failed || o == nil || o.Result == nil || o.Error != "" || wrongKind(r)
}

// wrongKind reports whether a run's result is one its lane can't return: a
// refinement comes from Refining alone, and Refining returns nothing else but a
// question; tickets come from Planning alone. Posting it as something it isn't
// would hide the mistake.
func wrongKind(r *runner.State) bool {
	if r.Outcome == nil || r.Outcome.Result == nil {
		return false
	}
	kind := r.Outcome.Result.Kind
	if kind == agentrun.Tickets {
		return r.Lane != lane.Planning
	}
	return kind != agentrun.Question && (kind == agentrun.Refinement) != (r.Lane == lane.Refining)
}

// builtNothing reports whether a Building run finished with a summary but
// pushed no commits.
func builtNothing(r *runner.State) bool {
	return r.Lane == lane.Building && !isFailure(r) && r.Outcome.Result.Kind != agentrun.Question && !r.Outcome.Pushed
}

// resultOf maps a finished run to what to post and where the card goes.
func resultOf(r *runner.State, openPR, neverPR bool) (PostKind, lane.Lane) {
	o := r.Outcome
	if r.TimedOut {
		return PostTimeout, lane.Blocked
	}
	if isFailure(r) {
		return PostFailure, lane.Blocked
	}
	if o.Result.Kind == agentrun.Question {
		return PostQuestion, lane.Blocked
	}
	if r.Lane == lane.Refining {
		return PostRefinement, lane.Backlog
	}
	if r.Lane == lane.Planning {
		return PostPlan, lane.PlanReview
	}
	if o.Pushed || openPR || o.Ahead && neverPR {
		// Ahead: an earlier run was stopped after it had pushed the work, and this
		// one found nothing left to do. The work is finished, and waits for review.
		return PostPR, lane.PRReview
	}
	return PostNoChanges, lane.Blocked
}

// BranchName is the branch a run on issue n works on.
func BranchName(n int, title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		switch {
		case ok:
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 40 {
		slug = slug[:40]
		if i := strings.LastIndexByte(slug, '-'); i > 0 {
			slug = slug[:i] // end on a whole word
		}
	}
	if slug == "" {
		return fmt.Sprintf("orthanc/%d", n)
	}
	return fmt.Sprintf("orthanc/%d-%s", n, slug)
}
