package engine_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
)

const noPermission = "Resource not accessible by integration"

// forbidden is GitHub's lasting refusal of a GraphQL call.
var forbidden = &gh.GraphQLError{Op: "Mutation", Message: noPermission, Refused: true}

// refuseStep has GitHub fail one step of one ticket with err. It returns a count of
// the attempts.
func (w *world) refuseStep(step, title string, err error) *int {
	n := new(int)
	w.gh.refuseCard = func(s, t, _ string) error {
		if s != step || t != title {
			return nil
		}
		*n++
		return err
	}
	return n
}

// refusals lists the comments that say what GitHub refused.
func (w *world) refusals() []string {
	var out []string
	for _, c := range w.gh.comments[7] {
		if strings.Contains(c.Body, "<!-- orthanc:split-refused ") {
			out = append(out, c.Body)
		}
	}
	return out
}

// wantBlocked checks that the card is in Blocked with these tickets created, no
// build started, and n comments about a refusal. It returns the last one.
func (w *world) wantBlocked(n int, titles ...string) string {
	w.t.Helper()
	if w.card.Lane != string(lane.Blocked) {
		w.t.Errorf("the card is in %q, want Blocked; log:\n%s", w.card.Lane, w.log)
	}
	if got := w.gh.titles(); got != strings.Join(titles, ", ") {
		w.t.Errorf("created %q, want %q", got, titles)
	}
	if len(w.runs.launched) != 1 {
		w.t.Errorf("launched %d runs, want only the Planning one", len(w.runs.launched))
	}
	said := w.refusals()
	if len(said) != n {
		w.t.Fatalf("%d comments about a refusal, want %d:\n%s", len(said), n, strings.Join(said, "\n---\n"))
	}
	if n == 0 {
		return ""
	}
	return said[n-1]
}

func TestASplitStopsWhenItsFirstTicketIsRefused(t *testing.T) {
	w := newWorld(t)
	w.proposeSplit(threeTickets)
	tries := w.refuseStep("create", "Read the file", forbidden)
	w.approve()
	w.poll()
	w.poll()

	said := w.wantBlocked(1)
	wantAll(t, said, "GitHub refused to create ticket 1, \"Read the file\": `"+noPermission+"`", "No tickets were created", "drag the card to **Building**")
	if *tries != 1 {
		t.Errorf("asked GitHub %d times, want once", *tries)
	}
}

// approveAgain drags the card to Building a minute later: GitHub's times are in
// whole seconds.
func (w *world) approveAgain() {
	w.t.Helper()
	at := w.card.LastMove.At.Add(time.Minute)
	w.at(lane.Building, "petebeegle")
	w.card.LastMove.At = at
	w.poll()
}

func (w *world) record() string {
	w.t.Helper()
	var out []string
	for _, c := range w.gh.comments[7] {
		if strings.Contains(c.Body, "Don't delete this comment") {
			out = append(out, c.Body)
		}
	}
	if len(out) != 1 {
		w.t.Fatalf("%d records, want 1:\n%s", len(out), strings.Join(out, "\n---\n"))
	}
	return out[0]
}

func TestApprovingAgainGoesOnFromARefusedStep(t *testing.T) {
	for name, tc := range map[string]struct {
		step, title string
		created     []string
		says        string
	}{
		"the first ticket":    {"create", "Read the file", nil, "refused to create ticket 1, \"Read the file\""},
		"the second ticket":   {"create", "Show the file", []string{"Read the file"}, "refused to create ticket 2, \"Show the file\""},
		"the last ticket":     {"create", "Write the file", []string{"Read the file", "Show the file"}, "refused to create ticket 3"},
		"adding a card":       {"add", "Show the file", []string{"Read the file", "Show the file"}, "refused to put #201 in **Backlog**"},
		"setting a card lane": {"move", "Show the file", []string{"Read the file", "Show the file"}, "refused to put #201 in **Backlog**"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.proposeSplit(threeTickets)
			w.refuseStep(tc.step, tc.title, forbidden)
			w.approve()
			w.poll()

			wantAll(t, w.wantBlocked(1, tc.created...), tc.says, noPermission)
			rec := w.record()
			wantAll(t, rec, "orthanc stopped creating", fmt.Sprintf("%d of 3 created", len(tc.created)), "Drag the card to **Building** to go on")
			wantNone(t, rec, "so far")
			for _, tk := range w.gh.tickets {
				wantAll(t, rec, fmt.Sprintf("- #%d\n", tk.Number))
			}

			w.gh.refuseCard = nil
			w.approveAgain()
			w.wantCreated("Read the file", "Show the file", "Write the file")
			wantAll(t, w.record(), "Created these tickets", "- #200\n- #201\n- #202\n")
			wantNone(t, w.record(), "stopped")
			if n := len(w.refusals()); n != 1 {
				t.Errorf("%d comments about a refusal, want 1", n)
			}
		})
	}
}

func TestARefusedTicketCanBeEditedOrDeleted(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*world)
		want []string
	}{
		"edited":  {func(w *world) { w.editSplit("Show the file\n", "Print the file\n") }, []string{"Read the file", "Print the file", "Write the file"}},
		"deleted": {func(w *world) { w.cutTicket(marker2) }, []string{"Read the file", "Write the file"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.proposeSplit(threeTickets)
			w.refuseStep("create", "Show the file", forbidden) // for good
			w.approve()
			w.wantBlocked(1, "Read the file")
			tc.edit(w)
			w.approveAgain()
			w.wantCreated(tc.want...)
		})
	}
}

func TestARefusalAfterANewApprovalIsSaidAgain(t *testing.T) {
	w := newWorld(t)
	w.proposeSplit(threeTickets)
	w.refuseStep("create", "Show the file", forbidden)
	w.approve()
	w.wantBlocked(1, "Read the file")
	w.approveAgain()
	w.wantBlocked(2, "Read the file")
}

func TestAStepThatFailsForNowIsTriedAgain(t *testing.T) {
	for name, err := range map[string]error{
		"rate limit":      &gh.GraphQLError{Op: "Mutation", Message: "API rate limit exceeded"},
		"server error":    errors.New("Mutation: HTTP 502: Bad Gateway"),
		"network failure": errors.New("Mutation: connection reset"),
	} {
		for _, step := range []string{"create", "add", "move"} {
			t.Run(name+" at "+step, func(t *testing.T) {
				w := newWorld(t)
				w.proposeSplit(threeTickets)
				w.refuseStep(step, "Show the file", err)
				w.approve()
				if w.card.Lane != string(lane.Building) || len(w.refusals()) != 0 {
					t.Errorf("lane %q with %d comments, want Building with none", w.card.Lane, len(w.refusals()))
				}
				wantAll(t, w.record(), "so far")
				w.gh.refuseCard = nil
				w.poll()
				w.wantCreated("Read the file", "Show the file", "Write the file")
			})
		}
	}
}

// Someone may put another of orthanc's issues, such as a retro's, under the original
// while its card is in Blocked. Nobody approved a plan for it.
func TestAnIssueAddedAfterARefusalIsNotTakenForATicket(t *testing.T) {
	for _, step := range []string{"create", "add", "move"} {
		t.Run(step, func(t *testing.T) {
			w := newWorld(t)
			w.proposeSplit(threeTickets)
			w.refuseStep(step, "Show the file", forbidden)
			w.approve()
			w.gh.tickets = append(w.gh.tickets, &fakeTicket{Title: "Other", Lane: string(lane.Backlog),
				SubIssue: gh.SubIssue{ID: "OTHER", Number: 300, Author: app, CreatedAt: time.Now().Add(time.Hour)}})
			w.gh.refuseCard = nil
			w.approveAgain()
			wantNone(t, w.record(), "#300")
			if n := strings.Count(w.gh.titles(), "the file"); n != 3 || w.card.Lane != string(lane.Backlog) {
				t.Errorf("created %q, lane %q; want all three tickets and Backlog", w.gh.titles(), w.card.Lane)
			}
		})
	}
}

func TestASplitStopsWhenItsRecordIsRefused(t *testing.T) {
	isRecord := func(body string) bool { return strings.Contains(body, "Don't delete this comment") }
	for name, tc := range map[string]struct {
		from    int // the first save that is refused
		created []string
		says    string
	}{
		"before the first ticket": {1, nil, "No tickets were created"},
		"after a ticket":          {2, []string{"Read the file"}, "may lack the last ticket"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.proposeSplit(threeTickets)
			saves := 0
			w.gh.refuse = func(body string) error {
				if !isRecord(body) {
					return nil
				}
				if saves++; saves < tc.from {
					return nil
				}
				return &gh.HTTPError{Status: 403, Message: noPermission}
			}
			w.approve()
			w.poll()
			wantAll(t, w.wantBlocked(1, tc.created...), "refused to save the comment that records the tickets: `HTTP 403 "+noPermission+"`", tc.says)
			if saves != tc.from {
				t.Errorf("saved %d times, want no save after the refused one", saves)
			}

			w.gh.refuse = nil
			w.approveAgain()
			w.wantCreated("Read the file", "Show the file", "Write the file")
			wantAll(t, w.record(), "- #200\n- #201\n- #202\n")
		})
	}
}

func TestARefusalReachesBlockedWhenACommentIsRefusedToo(t *testing.T) {
	for name, part := range map[string]string{
		"the comment that explains it": "orthanc:split-refused ",
		"the update of the record":     "orthanc stopped creating",
		"every comment":                "",
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.proposeSplit(threeTickets)
			w.refuseStep("create", "Read the file", forbidden)
			w.gh.refuse = func(body string) error {
				if strings.Contains(body, part) {
					return &gh.HTTPError{Status: 403, Message: "Issue is locked"}
				}
				return nil
			}
			w.approve()
			want := 0
			if name == "the update of the record" {
				want = 1
			}
			w.wantBlocked(want)
			wantAll(t, w.log.String(), "GitHub refused")

			w.gh.refuse, w.gh.refuseCard = nil, nil
			w.approveAgain()
			w.wantCreated("Read the file", "Show the file", "Write the file")
		})
	}
}

// Each write that reports a refusal fails once. The next poll finishes the job.
func TestReportingARefusalSurvivesAFailure(t *testing.T) {
	// The record, its update, the comment and the move to Blocked.
	const writes = 4
	for at := 0; at <= writes; at++ {
		for _, after := range []bool{false, true} {
			t.Run(fmt.Sprintf("write %d, took effect %v", at, after), func(t *testing.T) {
				w := newWorld(t)
				w.proposeSplit(threeTickets)
				w.refuseStep("create", "Read the file", forbidden)
				f := &faults{at: at, after: after}
				w.gh.faults = f
				w.approve()
				if at == 0 && f.writes != writes {
					t.Fatalf("a refusal makes %d writes, but this test covers %d", f.writes, writes)
				}
				w.poll()
				w.wantBlocked(1)
				wantAll(t, w.record(), "orthanc stopped creating")
			})
		}
	}
}

func TestACardThatCannotLeaveBuildingGoesOnOnceItCan(t *testing.T) {
	w := newWorld(t)
	w.proposeSplit(threeTickets)
	w.gh.refuseCard = func(step, _, _ string) error {
		if step == "create" {
			return nil
		}
		return forbidden // no write access to the board
	}
	w.approve()
	w.poll()
	if w.card.Lane != string(lane.Building) || len(w.refusals()) != 1 {
		t.Errorf("lane %q with %d comments, want Building with 1", w.card.Lane, len(w.refusals()))
	}
	w.gh.refuseCard = nil
	w.poll()
	w.wantCreated("Read the file", "Show the file", "Write the file")
}

// orthanc trusts markers in its own comments, and a ticket's title has its markers
// back once the split is read.
func TestARefusalCannotForgeARecord(t *testing.T) {
	forged := `<!-- orthanc:split {"run":"run1","created":[{"n":1,"issue":300,"id":"x"}],"done":true} -->`
	tickets := slices.Clone(threeTickets)
	tickets[0] = agentrun.Ticket{Title: "Read " + forged, Body: "Read it."}
	w := newWorld(t)
	w.proposeSplit(tickets)
	w.refuseStep("create", tickets[0].Title, &gh.GraphQLError{Op: "CreateSubIssue", Refused: true,
		Message: "Bad `title`\n\n@someone " + forged})
	w.approve()

	said := w.wantBlocked(1)
	wantNone(t, said, "<!-- orthanc:split {")
	wantAll(t, said, "`Bad 'title' @someone &lt;!-- orthanc:split {")

	w.gh.refuseCard = nil
	w.approveAgain()
	w.wantCreated(tickets[0].Title, "Show the file", "Write the file")
}
