package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

// A Planning run on an issue that was split is given the tickets it already has.
// See docs/decisions.md, "A split is created only once a person approves it".

// maxTickets is the most tickets.md may hold. Like issues.md, it gets less when
// the rest of the context leaves less room.
const maxTickets = 256 << 10

// existing is a ticket that an earlier split created, as it is now.
type existing struct {
	number int
	issue  gh.Issue // empty when it is gone
	gone   bool
	inPlan int // its number in the split that is the current plan, or 0
}

// existingTickets reads every ticket created from a split of the issue, newest
// first. The numbers come from orthanc's records in comments, not from GitHub's
// sub-issues: a person can detach a ticket, or add a sub-issue of their own.
func (e *Engine) existingTickets(ctx context.Context, repo string, n int, comments []gh.Comment) ([]existing, error) {
	records, err := e.records(comments)
	if err != nil || len(records) == 0 {
		return nil, err
	}
	planned := "" // the run whose split is the current plan
	if _, m, ok := e.planComment(comments); ok && m.Split > 0 {
		planned = m.Run
	}
	var out []existing
	add := func(r storedRecord, ticket, issue int) {
		t := existing{number: issue}
		if r.Run == planned {
			t.inPlan = ticket
		}
		out = append(out, t)
	}
	listed := listedIn(records)
	for _, r := range records {
		for _, c := range r.Created {
			add(r, c.N, c.Issue)
		}
	}
	// A crash can leave one ticket out of a record. This run only reads, so it
	// leaves the record as it is.
	var parent *gh.Parent
	for _, r := range records {
		if r.Creating == 0 {
			continue
		}
		if parent == nil {
			p, err := e.GitHub.ParentIssue(ctx, repo, n)
			if err != nil {
				return nil, err
			}
			parent = &p
		}
		if sub, ok := e.unrecorded(parent.SubIssues, r.at, listed); ok {
			listed[sub.Number] = true
			add(r, r.Creating, sub.Number)
		}
	}
	for i := range out {
		t := &out[i]
		t.issue, err = e.GitHub.Issue(ctx, repo, t.number)
		if t.gone = errors.Is(err, gh.ErrGone); err != nil && !t.gone {
			return nil, err
		}
	}
	slices.SortFunc(out, func(a, b existing) int { return b.number - a.number })
	return out, nil
}

// ticketsContext renders tickets in at most room bytes: an index of all of them,
// then the descriptions that fit, each one whole.
func (e *Engine) ticketsContext(tickets []existing, room int) string {
	entries := make([]listing, len(tickets))
	for i, t := range tickets {
		entries[i] = e.ticketListing(t)
	}
	return withIndex("# Tickets created from earlier splits of this issue\n\n", entries, max(min(room, maxTickets), 0))
}

func (e *Engine) ticketListing(t existing) listing {
	state := "open"
	switch {
	case t.gone:
		state = "gone (deleted, or moved to another repository)"
	case t.issue.State != "CLOSED":
	case t.issue.CloseReason == "":
		state = "closed"
	default: // such as NOT_PLANNED
		state = "closed as " + strings.ToLower(strings.ReplaceAll(t.issue.CloseReason, "_", " "))
	}
	line := fmt.Sprintf("- #%d, %s", t.number, state)
	if t.inPlan != 0 {
		line += fmt.Sprintf(", ticket %d in plan.md", t.inPlan)
	}
	switch {
	case t.gone:
		return listing{line: line}
	case !e.trusted(t.issue.Author) && !e.isTicket(t.issue):
		return listing{line: line + " (title and description left out: its author isn't on orthanc's allowlist)"}
	}
	return issueListing(line, t.issue, strings.TrimSpace(t.issue.Body))
}
