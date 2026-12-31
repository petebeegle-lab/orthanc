package engine_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// splitWorld is a world whose issue was split into threeTickets: #200 to #202.
func splitWorld(t *testing.T) *world {
	w := newWorld(t)
	w.proposeSplit(threeTickets)
	w.approve()
	w.wantCreated("Read the file", "Show the file", "Write the file")
	return w
}

// noTickets checks that a run was told of no tickets.
func noTickets(t *testing.T, r runner.Run) {
	t.Helper()
	if text, ok := r.Context["tickets.md"]; ok {
		t.Errorf("the %s run was given tickets.md:\n%s", r.Lane, text)
	}
	wantNone(t, r.Prompt, "tickets.md")
}

func TestPlanningASplitIssueAgainGetsItsTickets(t *testing.T) {
	r := splitWorld(t).start(lane.Planning)

	wantAll(t, r.Context["tickets.md"],
		"- #202, open, ticket 3 in plan.md: Write the file\n- #201, open, ticket 2 in plan.md: Show the file\n- #200, open, ticket 1 in plan.md: Read the file\n",
		"\n# Issue #200: Read the file\n\n"+unnamedLine+"\n\n"+threeTickets[0].Body+"\n",
		"\n# Issue #201: Show the file\n\n"+unnamedLine+"\n\n"+threeTickets[1].Body+"\n",
		"\n# Issue #202: Write the file\n\n"+unnamedLine+"\n\nWrite it.\n")
	// Wording may change freely, so these check key phrases only.
	wantAll(t, r.Prompt, "/context/tickets.md", "only what they don't cover", "even if it is only one", "nothing is left",
		"closed as not planned", "still only a proposal", "by its title alone")
}

func TestOnlyPlanningASplitIssueReadsTickets(t *testing.T) {
	w := newWorld(t)
	noTickets(t, w.start(lane.Planning))
	w.end(w.runs.launched[0], agentrun.Plan, "A plan.", lane.PlanReview)
	noTickets(t, w.start(lane.Planning)) // planned before, but never split
	if len(w.gh.issueReads) != 0 || w.gh.parentReads != 0 {
		t.Errorf("read issues %v and the parent %d times for an issue that was never split", w.gh.issueReads, w.gh.parentReads)
	}

	w = newWorld(t)
	w.proposeSplit(threeTickets)
	noTickets(t, w.start(lane.Planning)) // proposed, but never approved

	noTickets(t, splitWorld(t).start(lane.Refining))
	w = splitWorld(t)
	w.end(w.start(lane.Planning), agentrun.Plan, "One plan after all.", lane.PlanReview)
	noTickets(t, w.start(lane.Building))
}

func TestATicketIsShownAsItIsNow(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*fakeTicket)
		line   string
		body   string // "" when there is no section for it
	}{
		"edited": {func(tk *fakeTicket) { tk.Title, tk.Body = "Show both", "New text." },
			"- #201, open, ticket 2 in plan.md: Show both\n", "New text."},
		"completed": {func(tk *fakeTicket) { tk.Closed = "COMPLETED" },
			"- #201, closed as completed, ticket 2 in plan.md: Show the file\n", threeTickets[1].Body},
		"not planned": {func(tk *fakeTicket) { tk.Closed = "NOT_PLANNED" },
			"- #201, closed as not planned, ticket 2 in plan.md: Show the file\n", threeTickets[1].Body},
		"detached": {func(tk *fakeTicket) { tk.Detached = true },
			"- #201, open, ticket 2 in plan.md: Show the file\n", threeTickets[1].Body},
		"emptied": {func(tk *fakeTicket) { tk.Body = " \n" },
			"- #201, open, ticket 2 in plan.md: Show the file (no description)\n", ""},
		"gone": {func(tk *fakeTicket) { tk.Deleted = true },
			"- #201, gone (deleted, or moved to another repository), ticket 2 in plan.md\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			w := splitWorld(t)
			tc.change(w.gh.tickets[1])
			got := w.start(lane.Planning).Context["tickets.md"]
			wantAll(t, got, tc.line, "- #200, open", "- #202, open", "Write it.")
			if _, body, ok := strings.Cut(got, "\n# Issue #201: "); ok != (tc.body != "") || !strings.Contains(body, tc.body) {
				t.Errorf("tickets.md =\n%s\nwant the description %q", got, tc.body)
			}
		})
	}
}

func TestTicketsOfEverySplitAreListed(t *testing.T) {
	w := splitWorld(t)
	w.proposeSplit([]agentrun.Ticket{{Title: "Four", Body: "Do four."}, {Title: "Five", Body: "Do five."}})
	w.approve()
	got := w.start(lane.Planning).Context["tickets.md"]
	// Only the last split is in plan.md.
	wantAll(t, got, "- #204, open, ticket 2 in plan.md: Five\n- #203, open, ticket 1 in plan.md: Four\n- #202, open: Write the file\n- #201, open: Show the file\n- #200, open: Read the file\n")
}

// A crash between creating a ticket and recording it leaves the record behind.
func TestATicketThatACrashLeftOutIsListed(t *testing.T) {
	w := newWorld(t)
	w.proposeSplit(threeTickets)
	w.gh.faults = &faults{at: 6, after: true} // creates the second ticket
	w.approve()
	if w.gh.titles() != "Read the file, Show the file" {
		t.Fatalf("created %q before the failure", w.gh.titles())
	}
	before := w.gh.faults.writes

	r := w.start(lane.Planning)

	wantAll(t, r.Context["tickets.md"], "- #201, open, ticket 2 in plan.md: Show the file\n- #200, open, ticket 1 in plan.md: Read the file\n")
	wantNone(t, r.Context["tickets.md"], "#202")
	if n := w.gh.faults.writes - before; n != 1 { // the comment that says the run started
		t.Errorf("the launch made %d writes to GitHub, want 1", n)
	}
}

func TestARecordThatOrthancDidNotPostAddsNoTickets(t *testing.T) {
	w := splitWorld(t)
	record := w.lastComment().Body
	wantAll(t, record, "<!-- orthanc:split ")

	for _, author := range []string{"stranger", "petebeegle", namesake} {
		copied := newWorld(t)
		copied.gh.tickets = w.gh.tickets
		copied.gh.human(7, author, record)
		noTickets(t, copied.start(lane.Planning))
	}
	quoted := newWorld(t)
	quoted.gh.tickets = w.gh.tickets
	quoted.end(quoted.start(lane.Planning), agentrun.Plan, "Like this: "+record, lane.PlanReview)
	noTickets(t, quoted.start(lane.Planning))
}

func TestATicketByAnUntrustedAuthorShowsNoText(t *testing.T) {
	for name, tc := range map[string]struct {
		author string
		bot    bool
		shown  bool
	}{
		"allowlisted":                    {"petebeegle", false, true},
		"a stranger":                     {"stranger", false, false},
		"another bot":                    {"renovate", true, false},
		"a person with the App's name":   {"orthanc-petebeegle-labs", false, false},
		"an account that no longer is":   {"", false, false},
		"orthanc, as a ticket always is": {"orthanc-petebeegle-labs", true, true},
	} {
		t.Run(name, func(t *testing.T) {
			w := splitWorld(t)
			tk := w.gh.tickets[1]
			tk.Author, tk.Title, tk.Body = gh.Account{Login: tc.author, Bot: tc.bot}, "INJECTED title", "INJECTED body"
			got := w.start(lane.Planning).Context["tickets.md"]
			wantAll(t, got, "- #201, open")
			if n := strings.Count(got, "INJECTED"); (n > 0) != tc.shown {
				t.Errorf("tickets.md =\n%s\nwant the text shown: %v", got, tc.shown)
			}
			if !tc.shown {
				wantAll(t, got, "- #201, open, ticket 2 in plan.md (title and description left out: its author isn't on orthanc's allowlist)\n")
			}
		})
	}
}

func TestPlanningWaitsUntilItsTicketsCanBeRead(t *testing.T) {
	for name, tc := range map[string]struct {
		interrupted bool // which is when the parent is read too
		set         func(*fakeGitHub, error)
	}{
		"a ticket":   {false, func(f *fakeGitHub, err error) { f.issueErr = err }},
		"the parent": {true, func(f *fakeGitHub, err error) { f.parentErr = err }},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.proposeSplit(threeTickets)
			if tc.interrupted {
				w.gh.faults = &faults{at: 6, after: true}
			}
			w.approve()
			before := len(w.runs.launched)
			tc.set(w.gh, errFault)
			w.at(lane.Planning, "petebeegle")
			w.poll()
			if len(w.runs.launched) != before {
				t.Fatal("started a run without the tickets")
			}
			tc.set(w.gh, nil)
			w.poll()
			if len(w.runs.launched) != before+1 {
				t.Fatal("the next poll started no run")
			}
			wantAll(t, w.runs.launched[before].Context["tickets.md"], "- #201, open")
		})
	}
}

func TestTicketsThatDoNotFitAreLeftOutWhole(t *testing.T) {
	for name, tc := range map[string]struct{ body, comment, max int }{
		"over the file's limit": {120 << 10, 0, 256 << 10},
		"little room left":      {20 << 10, runner.MaxContext - 60<<10, 60 << 10},
	} {
		t.Run(name, func(t *testing.T) {
			w := splitWorld(t)
			each(w.gh.tickets, func(tk *fakeTicket) { tk.Body = strings.Repeat("b", tc.body) + "END" })
			w.gh.tickets[0].Body = "Small."
			if tc.comment > 0 {
				w.gh.tickets[1].Body += strings.Repeat("b", 40<<10) + "END"
				w.gh.human(7, "petebeegle", strings.Repeat("c", tc.comment))
			} else {
				w.gh.tickets[1].Body += strings.Repeat("b", 120<<10) + "END"
			}

			r := w.start(lane.Planning)

			got := r.Context["tickets.md"]
			if len(got) > tc.max || contextSize(r) > runner.MaxContext {
				t.Errorf("tickets.md is %d bytes (max %d), the context %d (max %d)", len(got), tc.max, contextSize(r), runner.MaxContext)
			}
			wantAll(t, got, "Write the file\n", "Show the file (body left out)\n", "Read the file\n", "\n# Issue #202: ", "bEND\n", "Small.")
			wantNone(t, got, "\n# Issue #201: ")
		})
	}
}

// split, approve, plan again and approve the new split. The second creation fails
// at each write in turn, before or after it took effect.
func TestApprovingANewSplitLeavesTheEarlierTicketsAlone(t *testing.T) {
	// The record; for each of two tickets the issue, the record, the card and its
	// move; the read of links, the link and the record; the finished record; and
	// the original's move.
	const writes = 1 + 2*4 + 3 + 1 + 1
	for at := 0; at <= writes; at++ {
		for _, after := range []bool{false, true} {
			t.Run(fmt.Sprintf("write %d, took effect %v", at, after), func(t *testing.T) {
				w := splitWorld(t)
				first := w.lastComment().Body
				w.gh.tickets[0].Closed, w.gh.tickets[1].Lane, w.gh.tickets[2].Detached = "COMPLETED", string(lane.PRReview), true
				var before []fakeTicket
				for _, tk := range w.gh.tickets {
					before = append(before, *tk)
				}
				w.proposeSplit([]agentrun.Ticket{{Title: "Four", Body: "Do four."}, {Title: "Five", Body: "Do five.", BlockedBy: []int{1}}})

				f := &faults{at: at, after: after}
				w.gh.faults = f
				w.at(lane.Building, "petebeegle")
				for range 3 {
					w.eng = w.engine(1)
					w.poll()
				}

				if at == 0 && f.writes != writes {
					t.Fatalf("a clean split makes %d writes, but this test covers %d", f.writes, writes)
				}
				if got := w.gh.titles(); got != "Read the file, Show the file, Write the file, Four, Five" {
					t.Errorf("created %q", got)
				}
				for i, tk := range before {
					if *w.gh.tickets[i] != tk {
						t.Errorf("#%d changed from %+v to %+v", tk.Number, tk, *w.gh.tickets[i])
					}
				}
				w.wantLinks("204<-203")
				if n := countMarkers(w.gh, 7, "split"); n != 2 {
					t.Errorf("%d records, want 2", n)
				}
				if !strings.Contains(w.gh.bodies(7), first) {
					t.Errorf("the first split's record changed from:\n%s", first)
				}
				if w.card.Lane != string(lane.Backlog) {
					t.Errorf("lane = %q, want Backlog", w.card.Lane)
				}
			})
		}
	}
}

func TestWhatIsLeftCanBeOneTicketOrNone(t *testing.T) {
	w := splitWorld(t)
	w.proposeSplit([]agentrun.Ticket{{Title: "The last bit", Body: "Do it."}})
	w.approve()
	w.wantCreated("Read the file", "Show the file", "Write the file", "The last bit")

	w = splitWorld(t)
	proposal := w.planComment().Body
	w.end(w.start(lane.Planning), agentrun.Question, "Nothing is left. What is missing?", lane.Blocked)
	if w.planComment().Body != proposal {
		t.Error("the question replaced the earlier proposal")
	}
	w.gh.human(7, "petebeegle", "Deleting the file.")
	r := w.start(lane.Planning)
	wantAll(t, r.Context["question.md"], "Nothing is left.")
	if !slices.Equal(w.gh.issueReads[3:], []int{200, 201, 202}) {
		t.Errorf("read issues %v, want each ticket once a launch", w.gh.issueReads)
	}
}

// Going on without a record could propose its tickets again. Approving any split
// here stops at the same record.
func TestPlanningWaitsWhileARecordCannotBeRead(t *testing.T) {
	w := splitWorld(t)
	c := w.lastComment()
	good := c.Body
	c.Body = strings.Replace(good, `"created":[`, `"created":`, 1)
	w.at(lane.Planning, "petebeegle")
	w.poll()
	if len(w.runs.launched) != 1 || !strings.Contains(w.log.String(), "read the tickets of earlier splits") {
		t.Fatalf("launched %d runs, want only the first; log:\n%s", len(w.runs.launched), w.log)
	}
	w.gh.comments[7][len(w.gh.comments[7])-1].Body = good
	w.poll()
	wantAll(t, w.runs.launched[1].Context["tickets.md"], "- #200, open")
}
