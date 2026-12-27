package engine

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// A Planning run can split a big issue into tickets, which orthanc creates once a
// person approves them. See docs/decisions.md, "A split is created only once a
// person approves it".

// proposed is one ticket as the split's comment holds it. N is the number in its
// marker. It stays the same when a person deletes another ticket, so it says which
// ticket an issue was created for.
type proposed struct {
	N int
	agentrun.Ticket
}

type ticketMarker struct {
	N int `json:"n"`
}

const (
	splitHeader = "**Split** from the planning run:"
	splitFooter = "---\nTo change it, edit or delete a ticket here, or comment and drag the card back to **Planning**. " +
		"To approve it, drag the card to **Building**: that creates these tickets in **Backlog** and starts no build."
)

// ticketsEnd follows the last ticket, so that the footer isn't read as part of it.
var ticketsEnd = marker.MustEncode("tickets-end", struct{}{})

// splitComment renders a proposal for the plan comment. Its plan marker comes
// last, as in any plan comment.
func (e *Engine) splitComment(run *runner.State, r *agentrun.Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n%s\n\n", splitHeader, hideMarkers(strings.TrimSpace(r.Body)))
	for i, t := range r.Tickets {
		fmt.Fprintf(&b, "%s\n%s\n\n", marker.MustEncode("ticket", ticketMarker{N: i + 1}), hideMarkers(ticketText(i+1, t)))
	}
	fmt.Fprintf(&b, "%s\n\n%s\n\n%s\n\n%s", ticketsEnd, splitFooter, e.logsLink(run),
		marker.MustEncode("plan", planMarker{Run: run.ID, Split: len(r.Tickets)}))
	return b.String()
}

func ticketText(n int, t agentrun.Ticket) string {
	return fmt.Sprintf("## Ticket %d: %s\n**Blocked by:** %s\n\n%s", n, strings.TrimSpace(t.Title), blockersText(t.BlockedBy), strings.TrimSpace(t.Body))
}

// blockersText lists tickets for a person to edit. It avoids "#1", which GitHub
// would link to issue 1.
func blockersText(by []int) string {
	if len(by) == 0 {
		return "nothing"
	}
	names := make([]string, len(by))
	for i, n := range by {
		names[i] = fmt.Sprintf("ticket %d", n)
	}
	return strings.Join(names, ", ")
}

var (
	// blockedByLine also matches a line with no colon, or with a bullet before it.
	blockedByLine = regexp.MustCompile(`(?i)^(?:[-+*][ \t]+)?[*_]*blocked[ \t]+by([^a-z0-9].*)?$`)
	blockerName   = regexp.MustCompile(`(?i)^ticket[ \t]+(\d+)$`)
)

// readBlockers takes the "Blocked by" line off the text below a ticket's heading.
// Only the first line there that isn't blank can be one, so that a ticket's own text
// can say "Blocked by:" below it. That line is one if it starts with the words at
// all: a mistyped one must not lose the blocker silently. Without the line, nothing
// blocks the ticket: proposals from before there were blockers don't have it.
func readBlockers(text string) (by []int, body string, err error) {
	first, rest, _ := strings.Cut(strings.TrimLeft(text, " \t\n"), "\n")
	m := blockedByLine.FindStringSubmatch(strings.TrimSpace(first))
	if m == nil {
		return nil, text, nil
	}
	list := strings.Trim(m[1], "*_: \t")
	if list == "" || strings.EqualFold(list, "nothing") {
		return nil, rest, nil
	}
	for name := range strings.SplitSeq(list, ",") {
		m := blockerName.FindStringSubmatch(strings.TrimSpace(name))
		if m == nil {
			return nil, "", errBlockersLine
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return nil, "", errBlockersLine
		}
		by = append(by, n)
	}
	return agentrun.SortBlockers(by), rest, nil
}

var errBlockersLine = errors.New("has a `Blocked by:` line that doesn't read like `Blocked by: ticket 1, ticket 2`, or `Blocked by: nothing`")

// checkBlockers names every ticket with a blocker that isn't an earlier ticket of
// the split. A person who deletes a ticket may have to change several others.
func checkBlockers(tickets []proposed) error {
	var problems []string
	for _, t := range tickets {
		if err := agentrun.ValidateBlockers(t.N, t.BlockedBy); err != nil {
			problems = append(problems, err.Error())
			continue
		}
		for _, b := range t.BlockedBy {
			if !slices.ContainsFunc(tickets, func(o proposed) bool { return o.N == b }) {
				problems = append(problems, fmt.Sprintf("ticket %d is blocked by ticket %d, which is no longer in the split", t.N, b))
			}
		}
	}
	if len(problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(problems, "; "))
}

// splitText renders a proposal for reading alone: the reason, then each ticket.
func splitText(reason string, tickets []proposed) string {
	parts := []string{strings.TrimSpace(reason)}
	for _, t := range tickets {
		parts = append(parts, ticketText(t.N, t.Ticket))
	}
	return strings.Join(parts, "\n\n")
}

// number gives tickets the numbers their comment would.
func number(tickets []agentrun.Ticket) []proposed {
	out := make([]proposed, len(tickets))
	for i, t := range tickets {
		out[i] = proposed{N: i + 1, Ticket: t}
	}
	return out
}

var hiddenMarker = regexp.MustCompile(`&((?:amp;)*)lt;!--`)

// hideMarkers escapes text so that it can't hold a marker, and showMarkers gives
// back exactly what it was. Unlike escapeMarkers, it must be undone: a ticket's
// text goes on into an issue.
func hideMarkers(s string) string {
	return escapeMarkers(hiddenMarker.ReplaceAllString(s, "&amp;${1}lt;!--"))
}

func showMarkers(s string) string {
	return hiddenMarker.ReplaceAllStringFunc(s, func(m string) string {
		if rest, ok := strings.CutPrefix(m, "&amp;"); ok {
			return "&" + rest
		}
		return "<!--"
	})
}

var (
	ticketMarkers = regexp.MustCompile(`<!-- orthanc:ticket .*?-->`)
	ticketHeading = regexp.MustCompile(`^#{1,6}[ \t]+Ticket[ \t]+(\d+)[ \t]*:[ \t]*(.*)$`)
)

// readSplit reads a proposal back from its comment, as a person may have edited
// it. A ticket whose text is gone is one they deleted. The error says what stops
// the proposal from being used, for a comment.
func readSplit(body string, m planMarker) (reason string, tickets []proposed, err error) {
	// GitHub's web editor can save a comment with CRLF line endings.
	body = strings.ReplaceAll(body, "\r\n", "\n")
	text, _, ok := strings.Cut(body, ticketsEnd)
	if !ok {
		return "", nil, errors.New("the hidden `orthanc:tickets-end` marker after the last ticket is gone, so orthanc can't tell where that ticket ends")
	}
	at := ticketMarkers.FindAllStringIndex(text, -1)
	if len(at) == 0 {
		return "", nil, errors.New("it has no tickets left")
	}
	reason = strings.TrimSpace(strings.TrimPrefix(text[:at[0][0]], splitHeader))
	sections := []string{reason} // checked below for a ticket whose marker is gone
	seen := map[int]bool{}
	for i, span := range at {
		var tm ticketMarker
		if ok, err := marker.Decode(text[span[0]:span[1]], "ticket", &tm); !ok || err != nil || tm.N < 1 {
			return "", nil, fmt.Errorf("the hidden marker of ticket %d in the list can't be read", i+1)
		}
		if seen[tm.N] {
			return "", nil, fmt.Errorf("two tickets have a hidden marker with the number %d", tm.N)
		}
		seen[tm.N] = true
		end := len(text)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		section := strings.TrimSpace(text[span[1]:end])
		if section == "" {
			continue
		}
		first, rest, _ := strings.Cut(section, "\n")
		h := ticketHeading.FindStringSubmatch(strings.TrimSpace(first))
		if h == nil {
			return "", nil, fmt.Errorf("ticket %d doesn't start with a heading like `## Ticket %d: its title`", tm.N, tm.N)
		}
		by, rest, err := readBlockers(rest)
		if err != nil {
			return "", nil, fmt.Errorf("ticket %d %w", tm.N, err)
		}
		t := proposed{N: tm.N, Ticket: agentrun.Ticket{Title: showMarkers(strings.TrimSpace(h[2])), Body: showMarkers(strings.TrimSpace(rest)), BlockedBy: by}}
		if err := t.Validate(); err != nil {
			return "", nil, fmt.Errorf("ticket %d can't be used: %w", tm.N, err)
		}
		tickets = append(tickets, t)
		sections = append(sections, rest)
	}
	// Without its marker, a ticket would be taken for the end of the one above.
	for _, s := range sections {
		for line := range strings.Lines(s) {
			h := ticketHeading.FindStringSubmatch(strings.TrimSpace(line))
			if h == nil {
				continue
			}
			if n, err := strconv.Atoi(h[1]); err == nil && n >= 1 && n <= m.Split && !seen[n] {
				return "", nil, fmt.Errorf("ticket %d has lost the hidden marker above its heading", n)
			}
		}
	}
	switch n := len(tickets); {
	case n == 0:
		return "", nil, errors.New("it has no tickets left")
	case n > agentrun.MaxTickets:
		return "", nil, fmt.Errorf("it has %d tickets, over the limit of %d", n, agentrun.MaxTickets)
	}
	if err := checkBlockers(tickets); err != nil {
		return "", nil, err
	}
	return showMarkers(reason), tickets, nil
}

// splitRecord is orthanc's record of what an approved split has created. It is in
// a comment of its own on the parent, so that nothing done to a ticket changes it.
type splitRecord struct {
	Run     string    `json:"run"` // the run whose proposal was approved
	Created []created `json:"created,omitempty"`
	// Creating is the ticket whose issue is about to be created: after a crash,
	// the only one that may exist without being in Created.
	Creating int  `json:"creating,omitempty"`
	Done     bool `json:"done,omitempty"`
}

type created struct {
	N      int    `json:"n"`
	Issue  int    `json:"issue"`
	ID     string `json:"id"`
	Placed bool   `json:"placed,omitempty"` // its card has been seen to
	// By is the tickets that block this one, as approved. Once Linked, the links
	// are a person's to change. Skipped is the blockers GitHub wouldn't link.
	By      []int `json:"by,omitempty"`
	Linked  bool  `json:"linked,omitempty"`
	Skipped []int `json:"skipped,omitempty"`
}

func (r splitRecord) has(n int) bool { return r.issue(n) != 0 }

// issue returns the issue created for ticket n, or 0.
func (r splitRecord) issue(n int) int {
	for _, c := range r.Created {
		if c.N == n {
			return c.Issue
		}
	}
	return 0
}

// records reads the record of every split approved on an issue. A plan can quote a
// marker, so a plan comment is never one.
func (e *Engine) records(comments []gh.Comment) ([]storedRecord, error) {
	var out []storedRecord
	for _, c := range comments {
		if !e.isSelf(c.Author) || endsWithPlan(c.Body) {
			continue
		}
		r := storedRecord{id: c.ID, at: c.CreatedAt}
		ok, err := marker.Decode(c.Body, "split", &r.splitRecord)
		if err != nil {
			// Going on without it could create its tickets again.
			return nil, err
		}
		if ok {
			out = append(out, r)
		}
	}
	return out, nil
}

// storedRecord is a record with the comment that holds it.
type storedRecord struct {
	splitRecord
	id int64
	at time.Time
}

// SplitState is what a card in Building has in place of a plan.
type SplitState int

// The states.
const (
	NoSplit         SplitState = iota
	SplitReady                 // tickets to create, or all created already
	SplitUnreadable            // an edit left a proposal orthanc can't read
)

func (s SplitState) String() string {
	return [...]string{"none", "ready", "unreadable"}[s]
}

// split is the proposal in an issue's current plan comment, and its record.
type split struct {
	run     string
	tickets []proposed
	problem error // why the proposal can't be read
	record  *storedRecord
	listed  map[int]bool // the issues in any split's record here
}

// blockers returns what blocks ticket n in the proposal as it reads now.
func (s *split) blockers(n int) []int {
	for _, t := range s.tickets {
		if t.N == n {
			return t.BlockedBy
		}
	}
	return nil
}

func (s *split) state() SplitState {
	switch {
	case s == nil:
		return NoSplit
	case s.problem != nil && (s.record == nil || !s.record.Done):
		return SplitUnreadable
	}
	return SplitReady
}

// currentSplit returns the split that is the issue's current plan, or nil.
func (e *Engine) currentSplit(ctx context.Context, repo string, n int) (*split, error) {
	comments, err := e.GitHub.Comments(ctx, repo, n)
	if err != nil {
		return nil, err
	}
	c, m, ok := e.planComment(comments)
	if !ok || m.Split == 0 {
		return nil, nil
	}
	s := &split{run: m.Run}
	_, s.tickets, s.problem = readSplit(c.Body, m)
	records, err := e.records(comments)
	if err != nil {
		return nil, err
	}
	s.listed = listedIn(records)
	for _, r := range records {
		if r.Run == m.Run {
			s.record = &r
			break
		}
	}
	return s, nil
}

// listedIn is the issues in any of the records.
func listedIn(records []storedRecord) map[int]bool {
	listed := map[int]bool{}
	for _, r := range records {
		for _, t := range r.Created {
			listed[t.Issue] = true
		}
	}
	return listed
}

// createTickets creates the approved tickets that don't exist yet, in order, and
// records each, then adds the links between them. It can stop anywhere and be run
// again: the record says which ticket was being created, and at most that one is
// missing from it.
func (e *Engine) createTickets(ctx context.Context, board gh.Board, c gh.Card) error {
	repo, n := c.Issue.Repo, c.Issue.Number
	s, err := e.currentSplit(ctx, repo, n)
	switch {
	case err != nil:
		return err
	case s.state() != SplitReady:
		return errors.New("the split changed since the poll began")
	case s.record != nil && s.record.Done:
		return nil
	}
	parent, err := e.GitHub.ParentIssue(ctx, repo, n)
	if err != nil {
		return err
	}
	rec := s.record
	if rec == nil {
		rec = &storedRecord{splitRecord: splitRecord{Run: s.run, Creating: s.tickets[0].N}}
		if rec.id, err = e.GitHub.CreateComment(ctx, repo, n, recordComment(rec.splitRecord, len(s.tickets))); err != nil {
			return err
		}
	} else {
		if rec.Creating != 0 {
			if sub, ok := e.unrecorded(parent.SubIssues, rec.at, s.listed); ok {
				rec.Created = append(rec.Created, created{N: rec.Creating, Issue: sub.Number, ID: sub.ID, By: s.blockers(rec.Creating)})
				rec.Creating = 0
				if err := e.saveRecord(ctx, repo, rec, len(s.tickets)); err != nil {
					return err
				}
			}
		}
		for i := range rec.Created {
			if err := e.place(ctx, board, &rec.Created[i]); err != nil {
				return err
			}
		}
	}
	for i, t := range s.tickets {
		if rec.has(t.N) {
			continue
		}
		if rec.Creating != t.N {
			rec.Creating = t.N
			if err := e.saveRecord(ctx, repo, rec, len(s.tickets)); err != nil {
				return err
			}
		}
		id, number, err := e.GitHub.CreateSubIssue(ctx, parent, t.Title, t.Body)
		if err != nil {
			return err
		}
		rec.Created = append(rec.Created, created{N: t.N, Issue: number, ID: id, By: t.BlockedBy})
		rec.Creating = 0
		for _, next := range s.tickets[i+1:] {
			if !rec.has(next.N) {
				rec.Creating = next.N
				break
			}
		}
		if err := e.saveRecord(ctx, repo, rec, len(s.tickets)); err != nil {
			return err
		}
		if err := e.place(ctx, board, &rec.Created[len(rec.Created)-1]); err != nil {
			return err
		}
		e.Log.InfoContext(ctx, "created a ticket from a split", "issue", n, "ticket", number)
	}
	rec.Creating = 0
	for i := range rec.Created {
		t := &rec.Created[i]
		if t.Linked || len(t.By) == 0 {
			continue
		}
		if err := e.link(ctx, repo, rec.splitRecord, t); err != nil {
			return err
		}
		if err := e.saveRecord(ctx, repo, rec, len(s.tickets)); err != nil {
			return err
		}
	}
	rec.Done = true
	return e.saveRecord(ctx, repo, rec, len(s.tickets))
}

// link adds the "blocked by" links that t lacks on GitHub. It skips one that
// GitHub refuses, or it would hold the card in Building for good.
func (e *Engine) link(ctx context.Context, repo string, r splitRecord, t *created) error {
	links, err := e.links(ctx, repo, t.Issue)
	if err != nil {
		return err
	}
	var skipped []int
	for _, n := range t.By {
		blocker := r.issue(n)
		if blocker == 0 { // an edit part way through removed the ticket
			skipped = append(skipped, n)
			continue
		}
		if slices.Contains(links, blocker) {
			continue
		}
		err := e.GitHub.AddBlockedBy(ctx, repo, t.Issue, blocker)
		if err == nil {
			continue
		}
		if !gh.IsRefused(err) {
			return err
		}
		e.Log.WarnContext(ctx, "GitHub refused a link between tickets", "ticket", t.Issue, "blocker", blocker, "err", err)
		// GitHub also refuses a link that someone has added since.
		if links, err = e.links(ctx, repo, t.Issue); err != nil {
			return err
		}
		if !slices.Contains(links, blocker) {
			skipped = append(skipped, n)
		}
	}
	t.Linked, t.Skipped = true, skipped
	return nil
}

// links lists what blocks an issue, which is nothing when GitHub refuses to say:
// the issue may have been deleted.
func (e *Engine) links(ctx context.Context, repo string, issue int) ([]int, error) {
	by, err := e.GitHub.BlockedBy(ctx, repo, issue)
	if gh.IsRefused(err) {
		return nil, nil
	}
	return by, err
}

// unrecorded finds the issue that a crash kept out of the record begun at since:
// a sub-issue that orthanc wrote after that and that no record lists. It
// doesn't look at the title or the description, which a person may have changed.
func (e *Engine) unrecorded(subs []gh.SubIssue, since time.Time, listed map[int]bool) (gh.SubIssue, bool) {
	i := slices.IndexFunc(subs, func(sub gh.SubIssue) bool {
		return sub.ByBot && e.isSelf(sub.Author) && !sub.CreatedAt.Before(since) && !listed[sub.Number]
	})
	if i < 0 {
		return gh.SubIssue{}, false
	}
	return subs[i], true
}

// place puts a new ticket's card in Backlog. The board may have added the card by
// itself, and someone may have moved it since, so a card with a lane is left there.
func (e *Engine) place(ctx context.Context, board gh.Board, t *created) error {
	if t.Placed {
		return nil
	}
	item, in, err := e.GitHub.AddCard(ctx, board.ID, t.ID)
	if gh.IsNotFound(err) {
		t.Placed = true // the ticket was deleted since
		return nil
	}
	if err != nil {
		return err
	}
	if in == "" {
		if err := e.move(ctx, board, gh.Card{ItemID: item}, lane.Backlog); err != nil {
			return err
		}
	}
	t.Placed = true
	return nil
}

func (e *Engine) saveRecord(ctx context.Context, repo string, r *storedRecord, total int) error {
	return e.GitHub.UpdateComment(ctx, repo, r.id, recordComment(r.splitRecord, total))
}

// recordComment renders a record: a list of the new issues, and its marker.
func recordComment(r splitRecord, total int) string {
	var b strings.Builder
	if r.Done {
		b.WriteString("Created these tickets from the approved split, in the order to build them. They are in **Backlog**, and each one's description is its plan: drag it to **Building** to build it.\n\n")
	} else {
		fmt.Fprintf(&b, "Creating the tickets from the approved split: %d of %d so far.\n\n", len(r.Created), total)
	}
	for _, t := range r.Created {
		fmt.Fprintf(&b, "- #%d\n", t.Issue)
	}
	if r.Done {
		b.WriteString(skippedLinks(r))
	}
	return b.String() + "\nDon't delete this comment: it is how orthanc knows not to create them again.\n\n" + marker.MustEncode("split", r)
}

// skippedLinks lists the links that GitHub refused, or "" when there are none.
func skippedLinks(r splitRecord) string {
	var b strings.Builder
	for _, t := range r.Created {
		for _, n := range t.Skipped {
			blocker := fmt.Sprintf("ticket %d, which wasn't created", n)
			if issue := r.issue(n); issue != 0 {
				blocker = fmt.Sprintf("#%d", issue)
			}
			fmt.Fprintf(&b, "- #%d blocked by %s\n", t.Issue, blocker)
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return "\nThese links couldn't be added, so add any you still want by hand:\n\n" + b.String()
}

// postUnreadable says why a split can't be created as it is, once for each time
// the card is moved to Building.
func (e *Engine) postUnreadable(ctx context.Context, c gh.Card) error {
	s, err := e.currentSplit(ctx, c.Issue.Repo, c.Issue.Number)
	if err != nil {
		return err
	}
	if s.state() != SplitUnreadable {
		return errors.New("the split changed since the poll began")
	}
	id := s.run
	if c.LastMove != nil {
		id += "@" + strconv.FormatInt(c.LastMove.At.Unix(), 10)
	}
	return e.postOnce(ctx, c.Issue.Repo, c.Issue.Number, "split-problem", id, fmt.Sprintf(
		"No tickets were created, because orthanc can't read the split as it was edited: %s.\n\nFix the comment and drag the card to **Building** again, or drag it to **Planning** for a new split.",
		escapeMarkers(s.problem.Error())))
}

// isTicket reports whether orthanc created the issue, which it does only for a
// split that an allowlisted person approved. No edit to the issue changes its
// author. GitHub must call the author a bot: a person can have a login like the
// App's name.
func (e *Engine) isTicket(is gh.Issue) bool { return is.ByBot && e.isSelf(is.Author) }

// planFor returns the plan to build an issue from: orthanc's plan comment, else a
// ticket's description, which was approved with the split.
func (e *Engine) planFor(is gh.Issue, comments []gh.Comment) (string, bool) {
	if plan, ok := e.plan(comments); ok {
		return plan, true
	}
	body := strings.TrimSpace(is.Body)
	return body, e.isTicket(is) && body != ""
}
