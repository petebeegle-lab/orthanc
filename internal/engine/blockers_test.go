package engine_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
)

// fakeLinks is the "blocked by" links in an in-memory GitHub.
type fakeLinks struct {
	by    map[int][]int // the blockers of each issue
	added []string      // every link added, as "blocked<-blocker"
	// refuse is what GitHub answers a call about these two issues with, if
	// anything. blocker is 0 for a read.
	refuse func(number, blocker int) error
}

func (f *fakeGitHub) BlockedBy(_ context.Context, _ string, number int) ([]int, error) {
	if f.links.refuse != nil {
		if err := f.links.refuse(number, 0); err != nil {
			return nil, err
		}
	}
	return slices.Clone(f.links.by[number]), f.faults.do(func() {})
}

func (f *fakeGitHub) AddBlockedBy(_ context.Context, _ string, number, blocker int) error {
	if f.links.refuse != nil {
		if err := f.links.refuse(number, blocker); err != nil {
			return err
		}
	}
	return f.faults.do(func() {
		if f.links.by == nil {
			f.links.by = map[int][]int{}
		}
		f.links.by[number] = append(f.links.by[number], blocker)
		f.links.added = append(f.links.added, fmt.Sprintf("%d<-%d", number, blocker))
	})
}

// chained is threeTickets with the third blocked by the other two.
func chained() []agentrun.Ticket {
	ts := slices.Clone(threeTickets)
	ts[2].BlockedBy = []int{1, 2}
	return ts
}

const marker2 = "<!-- orthanc:ticket {\"n\":2} -->\n"

// wantLinks checks every link added since the start, in order.
func (w *world) wantLinks(want ...string) {
	w.t.Helper()
	if !slices.Equal(w.gh.links.added, want) {
		w.t.Errorf("added links %q, want %q; log:\n%s", w.gh.links.added, want, w.log)
	}
}

func TestASplitShowsWhatBlocksEachTicket(t *testing.T) {
	w := newWorld(t)
	w.proposeSplit(chained())
	wantAll(t, w.lastComment().Body,
		"## Ticket 1: Read the file\n**Blocked by:** nothing\n",
		"## Ticket 2: Show the file\n**Blocked by:** nothing\n",
		"## Ticket 3: Write the file\n**Blocked by:** ticket 1, ticket 2\n")

	w.editSplit("ticket 1, ticket 2", "ticket 2")
	wantAll(t, w.start(lane.Planning).Context["plan.md"], "## Ticket 3: Write the file\n**Blocked by:** ticket 2\n\n"+unnamedLine+"\n\nWrite it.")
}

func TestABadBlockerCreatesNothingAndGoesBackToReview(t *testing.T) {
	line := func(to string) func(*world) {
		return func(w *world) { w.editSplit("**Blocked by:** ticket 1, ticket 2", "**Blocked by:** "+to) }
	}
	for name, tc := range map[string]struct {
		edit func(*world)
		says string
	}{
		"itself":        {line("ticket 3"), "ticket 3 is blocked by ticket 3, but only tickets 1 to 2 come before it"},
		"a later one":   {func(w *world) { w.editSplit("**Blocked by:** nothing", "**Blocked by:** ticket 2") }, "ticket 1 is blocked by ticket 2, but no ticket comes before it"},
		"an issue":      {line("#1"), "ticket 3 has a `Blocked by:` line"},
		"other words":   {line("ticket 1 and more"), "ticket 3 has a `Blocked by:` line"},
		"a deleted one": {func(w *world) { w.cutTicket(marker2) }, "ticket 3 is blocked by ticket 2, which is no longer in the split"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.proposeSplit(chained())
			tc.edit(w)
			w.approve()
			if len(w.gh.tickets) != 0 || w.card.Lane != string(lane.PlanReview) {
				t.Errorf("created %q, lane %q; want nothing created and Plan Review", w.gh.titles(), w.card.Lane)
			}
			wantAll(t, w.lastComment().Body, "No tickets were created", tc.says)
		})
	}

	t.Run("every ticket at fault is named", func(t *testing.T) {
		ts := chained()
		ts[1].BlockedBy = []int{1}
		w := newWorld(t)
		w.proposeSplit(ts)
		w.cutTicket("<!-- orthanc:ticket {\"n\":1} -->\n")
		w.approve()
		wantAll(t, w.lastComment().Body, "ticket 2 is blocked by ticket 1, which", "ticket 3 is blocked by ticket 1, which")
	})
}

func TestApprovingASplitLinksItsTickets(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*world)
		want []string
	}{
		"as proposed": {func(*world) {}, []string{"202<-200", "202<-201"}},
		"added": {func(w *world) {
			w.editSplit("Show the file\n**Blocked by:** nothing", "Show the file\n**Blocked by:** Ticket 1")
		}, []string{"201<-200", "202<-200", "202<-201"}},
		"changed":      {func(w *world) { w.editSplit("ticket 1, ticket 2", "ticket 2") }, []string{"202<-201"}},
		"repeated":     {func(w *world) { w.editSplit("ticket 1, ticket 2", "ticket 2, ticket 2") }, []string{"202<-201"}},
		"removed":      {func(w *world) { w.editSplit("ticket 1, ticket 2", "nothing") }, nil},
		"list cleared": {func(w *world) { w.editSplit("ticket 1, ticket 2", "") }, nil},
		"without bold": {func(w *world) { w.editSplit("**Blocked by:** ticket 1, ticket 2", "Blocked by: ticket 1") }, []string{"202<-200"}},
		"CRLF":         {func(w *world) { c := w.planComment(); c.Body = strings.ReplaceAll(c.Body, "\n", "\r\n") }, []string{"202<-200", "202<-201"}},
		"no lines":     {func(w *world) { w.editSplit("**Blocked by:** ticket 1, ticket 2\n", "") }, nil},
		"text like it below the line": {func(w *world) {
			w.editSplit(unnamedLine+"\n\n## Approach", unnamedLine+"\nBlocked by: a decision.\n\n- Blocked by ticket 9")
		}, []string{"202<-200", "202<-201"}},
		"in the text": {func(w *world) { w.editSplit("Read it.", "**Blocked by:** ticket 9") }, []string{"202<-200", "202<-201"}},
		"first deleted": {func(w *world) {
			w.editSplit("ticket 1, ticket 2", "ticket 2")
			w.cutTicket("<!-- orthanc:ticket {\"n\":1} -->\n")
		}, []string{"201<-200"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.proposeSplit(chained())
			tc.edit(w)
			w.approve()
			w.poll()

			w.wantLinks(tc.want...)
			for _, tk := range w.gh.tickets {
				if strings.Contains(tk.Body, "ticket 1") || strings.Contains(tk.Body, "nothing") {
					t.Errorf("#%d's description holds the line:\n%s", tk.Number, tk.Body)
				}
			}
			if w.card.Lane != string(lane.Backlog) {
				t.Errorf("lane = %q, want Backlog", w.card.Lane)
			}
			wantNone(t, w.lastComment().Body, "couldn't be added")
		})
	}
}

// Every read of links and every write fails in turn, before or after it took
// effect, with a new Engine at each poll.
func TestLinksSurviveAFailureAtEveryStep(t *testing.T) {
	// The clean steps: 15 as in TestASplitSurvivesAFailureAtEveryWrite, then for
	// tickets 2 and 3 the read, each link, and the record.
	const steps = 15 + (1 + 1 + 1) + (1 + 2 + 1)
	for at := 0; at <= steps; at++ {
		for _, after := range []bool{false, true} {
			t.Run(fmt.Sprintf("step %d, took effect %v", at, after), func(t *testing.T) {
				ts := chained()
				ts[1].BlockedBy = []int{1}
				w := newWorld(t)
				w.proposeSplit(ts)
				f := &faults{at: at, after: after}
				w.gh.faults = f
				w.at(lane.Building, "petebeegle")
				for range 3 {
					w.eng = w.engine(1)
					w.poll()
				}
				if at == 0 && f.writes != steps {
					t.Fatalf("a clean split takes %d steps, but this test covers %d", f.writes, steps)
				}
				w.wantCreated("Read the file", "Show the file", "Write the file")
				w.wantLinks("201<-200", "202<-200", "202<-201")
			})
		}
	}
}

func TestALinkIsMadeFromTheBlockersThatWereApproved(t *testing.T) {
	w := newWorld(t)
	w.proposeSplit(chained())
	w.gh.links.refuse = func(int, int) error { return errFault }
	w.approve()
	if len(w.gh.tickets) != 3 || w.card.Lane != string(lane.Building) {
		t.Fatalf("created %q, lane %q; want all three, still in Building", w.gh.titles(), w.card.Lane)
	}
	w.editSplit("ticket 1, ticket 2", "nothing")
	w.gh.links.refuse = nil
	w.poll()
	w.wantLinks("202<-200", "202<-201")
}

func TestAMistypedBlockersLineIsNotDroppedSilently(t *testing.T) {
	const line = "**Blocked by:** ticket 1, ticket 2"
	for name, tc := range map[string]struct {
		to   string
		want []string // the links; none when it can't be read
	}{
		"no colon":               {"Blocked by ticket 1", []string{"202<-200"}},
		"no colon, bold":         {"**Blocked by** ticket 1, ticket 2", []string{"202<-200", "202<-201"}},
		"all of it bold":         {"**Blocked by: ticket 1**", []string{"202<-200"}},
		"a bullet":               {"- Blocked by: ticket 1", []string{"202<-200"}},
		"a bullet, bold":         {"* **Blocked by:** ticket 2", []string{"202<-201"}},
		"a blank line above":     {"\n" + line, []string{"202<-200", "202<-201"}},
		"all three":              {"\n \n- blocked by ticket 2", []string{"202<-201"}},
		"no colon, no such name": {"Blocked by ticket 1 and ticket 2", nil},
		"a bullet and an issue":  {"- Blocked by: #1", nil},
		"a blank line and words": {"\nBlocked by: the first", nil},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.proposeSplit(chained())
			w.editSplit(line, tc.to)
			w.approve()
			w.wantLinks(tc.want...)
			if tc.want == nil {
				if len(w.gh.tickets) != 0 || w.card.Lane != string(lane.PlanReview) {
					t.Errorf("created %q, lane %q; want nothing created and Plan Review", w.gh.titles(), w.card.Lane)
				}
				wantAll(t, w.lastComment().Body, "No tickets were created", "ticket 3 has a `Blocked by:` line")
				return
			}
			w.wantCreated("Read the file", "Show the file", "Write the file")
			if t.Failed() {
				return
			}
			if got := w.gh.tickets[2].Body; got != unnamedLine+"\n\nWrite it." {
				t.Errorf("the ticket's description = %q, want it without the blockers", got)
			}
		})
	}
}

// Reordering the proposal can put a blocked ticket before its blocker, which can
// then be deleted before it exists.
func TestABlockerThatWasNeverCreatedIsReported(t *testing.T) {
	w := newWorld(t)
	w.proposeSplit(chained())
	c := w.planComment()
	i, j := strings.Index(c.Body, marker2), strings.Index(c.Body, "<!-- orthanc:ticket {\"n\":3}")
	second := c.Body[i:j]
	w.cutTicket(marker2)
	w.editSplit("<!-- orthanc:tickets-end", second+"<!-- orthanc:tickets-end")
	w.gh.faults = &faults{at: 8} // the card of ticket 3, once it is recorded
	w.approve()
	w.editSplit(second, "")
	w.editSplit("ticket 1, ticket 2", "ticket 1")
	w.poll()
	w.wantCreated("Read the file", "Write the file")
	w.wantLinks("201<-200")
	wantAll(t, w.lastComment().Body, "- #201 blocked by ticket 2, which wasn't created")
}

func TestALinkRemovedByHandStaysRemoved(t *testing.T) {
	w := newWorld(t)
	w.proposeSplit(chained())
	w.approve()
	w.gh.links.by[202] = nil
	w.approve()
	w.poll()
	w.wantLinks("202<-200", "202<-201")
	if w.card.Lane != string(lane.Backlog) {
		t.Errorf("lane = %q, want Backlog", w.card.Lane)
	}
}

// A ticket that is marked linked is a person's, even while others still need links.
func TestALinkRemovedByHandDuringTheLinkPassStaysRemoved(t *testing.T) {
	ts := chained()
	ts[1].BlockedBy = []int{1}
	w := newWorld(t)
	w.proposeSplit(ts)
	w.gh.links.refuse = func(number, _ int) error {
		if number == 202 {
			return errFault
		}
		return nil
	}
	w.approve()
	w.wantLinks("201<-200")
	wantAll(t, w.lastComment().Body, `"linked":true`)

	w.gh.links.by[201] = nil
	w.gh.links.refuse = nil
	w.poll()

	w.wantLinks("201<-200", "202<-200", "202<-201") // #201's isn't added again
	if by := w.gh.links.by[201]; len(by) != 0 || w.card.Lane != string(lane.Backlog) {
		t.Errorf("#201 is blocked by %v, lane %q; want no link, and Backlog", by, w.card.Lane)
	}
}

func TestALinkGitHubRefusesIsSkippedAndReported(t *testing.T) {
	for _, status := range []int{403, 404, 410, 422} {
		refusal := &gh.HTTPError{Method: "POST", URL: "u", Status: status, Message: "no"}
		for name, tc := range map[string]struct {
			refuse  func(w *world) func(number, blocker int) error
			added   []string
			skipped []string
		}{
			"one link": {func(*world) func(int, int) error {
				return func(_, blocker int) error {
					if blocker == 200 {
						return refusal
					}
					return nil
				}
			}, []string{"202<-201"}, []string{"- #202 blocked by #200\n"}},
			"every call about a ticket": {func(*world) func(int, int) error {
				return func(int, int) error { return refusal }
			}, nil, []string{"- #202 blocked by #200\n", "- #202 blocked by #201\n"}},
			"a link someone else just added": {func(w *world) func(int, int) error {
				return func(_, blocker int) error {
					if blocker == 200 {
						w.gh.links.by = map[int][]int{202: {200}}
						return refusal
					}
					return nil
				}
			}, []string{"202<-201"}, nil},
		} {
			t.Run(fmt.Sprintf("%d, %s", status, name), func(t *testing.T) {
				w := newWorld(t)
				w.proposeSplit(chained())
				w.gh.links.refuse = tc.refuse(w)
				w.approve()
				w.wantCreated("Read the file", "Show the file", "Write the file")
				w.wantLinks(tc.added...)
				body := w.lastComment().Body
				wantAll(t, body, tc.skipped...)
				if got := strings.Count(body, " blocked by #"); got != len(tc.skipped) {
					t.Errorf("reported %d links, want %d:\n%s", got, len(tc.skipped), body)
				}
			})
		}
	}
}

func TestALinkThatMayWorkLaterIsRetried(t *testing.T) {
	for name, err := range map[string]error{
		"500":              &gh.HTTPError{Status: 500},
		"429":              &gh.HTTPError{Status: 429, RateLimited: true},
		"403, rate limit":  &gh.HTTPError{Status: 403, RateLimited: true},
		"no answer at all": errFault,
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.proposeSplit(chained())
			w.gh.links.refuse = func(_, blocker int) error {
				if blocker == 201 {
					return err
				}
				return nil
			}
			w.approve()
			if w.card.Lane != string(lane.Building) {
				t.Errorf("lane = %q, want Building until the link is made", w.card.Lane)
			}
			w.gh.links.refuse = nil
			w.poll()
			w.wantCreated("Read the file", "Show the file", "Write the file")
			w.wantLinks("202<-200", "202<-201")
			wantNone(t, w.lastComment().Body, "couldn't be added")
		})
	}
}

// The links inform a person. They don't stop one.
func TestABlockedTicketCanBeStarted(t *testing.T) {
	w := newWorld(t)
	w.proposeSplit(chained())
	w.approve()
	w.wantLinks("202<-200", "202<-201")
	w.openTicket(w.gh.tickets[2])
	if r := w.start(lane.Building); r.Issue != 202 || r.Context["plan.md"] != "Write it." {
		t.Errorf("run = %+v, want a build of #202", r)
	}
}
