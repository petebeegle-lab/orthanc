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
	"github.com/petebeegle-lab/orthanc/internal/tier"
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
	// tierLine goes on into the ticket's description. It is empty in a split from
	// before tickets had tiers. lost is set if an edit left the split's line unreadable.
	tierLine string
	lost     *lostTier
}

// description is that of the issue to create.
func (t proposed) description() string {
	if t.tierLine == "" {
		return t.Body
	}
	return t.tierLine + "\n\n" + t.Body
}

const (
	splitHeader = "**Split** from the planning run:"
	splitFooter = "---\nTo change it, edit or delete a ticket here, or comment and drag the card back to **Planning**. " +
		"To change a ticket's build tier, edit the word after its \"Build tier:\" to hard, normal, small or mechanical. " +
		"To approve it, drag the card to **Building**: that creates these tickets in **Backlog** and starts no build."
)

// ticketsEnd follows the last ticket, so that the footer isn't read as part of it.
var ticketsEnd = marker.MustEncode("tickets-end", struct{}{})

// splitComment renders a proposal for the plan comment. Its plan marker comes
// last, as in any plan comment.
func (e *Engine) splitComment(run *runner.State, r *agentrun.Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n%s\n\n", splitHeader, hideMarkers(strings.TrimSpace(r.Body)))
	for _, t := range number(r.Tickets) {
		b.WriteString(ticketList.write(ticketEntry(t)) + "\n\n")
	}
	fmt.Fprintf(&b, "%s\n\n%s\n\n%s\n\n%s", ticketsEnd, splitFooter, e.logsLink(run),
		marker.MustEncode("plan", planMarker{Run: run.ID, Split: len(r.Tickets), TicketTiers: true}))
	return b.String()
}

func ticketEntry(t proposed) numberedEntry {
	return numberedEntry{n: t.N, title: t.Title, text: fmt.Sprintf("**Blocked by:** %s\n\n%s", blockersText(t.BlockedBy), strings.TrimSpace(t.description()))}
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
		parts = append(parts, ticketList.plain(ticketEntry(t)))
	}
	return strings.Join(parts, "\n\n")
}

// number gives tickets the numbers their comment would.
func number(tickets []agentrun.Ticket) []proposed {
	out := make([]proposed, len(tickets))
	for i, t := range tickets {
		out[i] = proposed{N: i + 1, Ticket: t, tierLine: tierLine(t.Tier, t.TierReason)}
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

// numberedList is a list in GitHub that a person may edit before orthanc creates an
// issue from each entry: a hidden marker with the entry's number, then a heading
// with its number and title, then its text.
type numberedList struct {
	kind              string // the marker's
	level, name       string // of the heading, such as "##" and "Ticket"
	markers, headings *regexp.Regexp
}

func newNumberedList(kind, level, name string) numberedList {
	return numberedList{kind: kind, level: level, name: name,
		markers:  regexp.MustCompile(`<!-- orthanc:` + kind + ` .*?-->`),
		headings: regexp.MustCompile(`^#{1,6}[ \t]+` + strings.ReplaceAll(name, " ", `[ \t]+`) + `[ \t]+(\d+)[ \t]*:[ \t]*(.*)$`)}
}

// numberedEntry is one entry of a numberedList. Its text can still hold hidden markers.
type numberedEntry struct {
	n           int
	title, text string
}

type entryMarker struct {
	N int `json:"n"`
}

// write renders one entry. text goes directly below the heading.
func (l numberedList) write(en numberedEntry) string {
	return marker.MustEncode(l.kind, entryMarker{N: en.n}) + "\n" + hideMarkers(l.plain(en))
}

func (l numberedList) plain(en numberedEntry) string {
	return fmt.Sprintf("%s %s %d: %s\n%s", l.level, l.name, en.n, strings.TrimSpace(en.title), en.text)
}

// read gives back what is before the first entry, and the entries. One whose text
// is gone is one that a person deleted. count is how many there were at first. The
// error says what can't be read, for a comment.
func (l numberedList) read(text string, count int) (before string, entries []numberedEntry, err error) {
	noun := strings.ToLower(l.name)
	at := l.markers.FindAllStringIndex(text, -1)
	before = text
	if len(at) > 0 {
		before = text[:at[0][0]]
	}
	sections := []string{before} // checked below for an entry whose marker is gone
	seen := map[int]bool{}
	for i, span := range at {
		var m entryMarker
		if ok, err := marker.Decode(text[span[0]:span[1]], l.kind, &m); !ok || err != nil || m.N < 1 {
			return "", nil, fmt.Errorf("the hidden marker of %s %d in the list can't be read", noun, i+1)
		}
		if seen[m.N] {
			return "", nil, fmt.Errorf("two %ss have a hidden marker with the number %d", noun, m.N)
		}
		seen[m.N] = true
		end := len(text)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		section := strings.TrimSpace(text[span[1]:end])
		if section == "" {
			continue
		}
		first, rest, _ := strings.Cut(section, "\n")
		h := l.headings.FindStringSubmatch(strings.TrimSpace(first))
		if h == nil {
			return "", nil, fmt.Errorf("%s %d doesn't start with a heading like `%s %s %d: its title`", noun, m.N, l.level, l.name, m.N)
		}
		entries = append(entries, numberedEntry{n: m.N, title: strings.TrimSpace(h[2]), text: rest})
		sections = append(sections, rest)
	}
	// Without its marker, an entry would be taken for the end of the one above.
	for _, s := range sections {
		for line := range strings.Lines(s) {
			h := l.headings.FindStringSubmatch(strings.TrimSpace(line))
			if h == nil {
				continue
			}
			if n, err := strconv.Atoi(h[1]); err == nil && n >= 1 && n <= count && !seen[n] {
				return "", nil, fmt.Errorf("%s %d has lost the hidden marker above its heading", noun, n)
			}
		}
	}
	return before, entries, nil
}

var ticketList = newNumberedList("ticket", "##", "Ticket")

// readSplit reads a proposal back from its comment, as a person may have edited
// it. The error says what stops the proposal from being used, for a comment.
func readSplit(body string, m planMarker) (reason string, tickets []proposed, err error) {
	// GitHub's web editor can save a comment with CRLF line endings.
	body = strings.ReplaceAll(body, "\r\n", "\n")
	text, _, ok := strings.Cut(body, ticketsEnd)
	if !ok {
		return "", nil, errors.New("the hidden `orthanc:tickets-end` marker after the last ticket is gone, so orthanc can't tell where that ticket ends")
	}
	reason, entries, err := ticketList.read(text, m.Split)
	if err != nil {
		return "", nil, err
	}
	for _, en := range entries {
		t, err := readTicket(en, m.TicketTiers)
		if err != nil {
			return "", nil, fmt.Errorf("ticket %d %w", en.n, err)
		}
		if err := t.Validate(); err != nil {
			return "", nil, fmt.Errorf("ticket %d can't be used: %w", en.n, err)
		}
		tickets = append(tickets, t)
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
	reason = strings.TrimSpace(strings.TrimPrefix(reason, splitHeader))
	return showMarkers(reason), tickets, nil
}

// readTicket reads one ticket back. tiers says that orthanc wrote a tier line there.
func readTicket(en numberedEntry, tiers bool) (proposed, error) {
	text := en.text
	var line, word string
	if tiers {
		// A person may have put it above the blockers, which are read only from the
		// first text.
		line, word, text, _ = cutTierLine(text)
	}
	by, text, err := readBlockers(text)
	if err != nil {
		return proposed{}, err
	}
	if tiers && line == "" {
		line, word, text, _ = cutTierLine(text)
	}
	t := proposed{N: en.n, Ticket: agentrun.Ticket{Title: showMarkers(en.title), Body: showMarkers(strings.TrimSpace(text)), BlockedBy: by}}
	if tiers {
		t.tierLine, t.lost = ticketTierLine(showMarkers(line), word)
	}
	return t, nil
}

// splitRecord is orthanc's record of what an approved split has created. It is in
// a comment of its own on the parent, so that nothing done to a ticket changes it.
type splitRecord struct {
	Run string `json:"run"` // the run whose proposal was approved
	progress
}

// progress is how far orthanc is with creating the issues of a list.
type progress struct {
	Created []created `json:"created,omitempty"`
	// Creating is the entry whose issue is about to be created: after a crash,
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
	// Tier means that orthanc wrote a tier line at the top of the description, and
	// LostTier that it made it normal because it couldn't read the split's.
	Tier     bool      `json:"tier,omitempty"`
	LostTier *lostTier `json:"lostTier,omitempty"`
}

func (r progress) has(n int) bool { return r.issue(n) != 0 }

// issue returns the issue created for entry n, or 0.
func (r progress) issue(n int) int {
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
	tiers   bool // its tickets have tier lines
	tickets []proposed
	problem error // why the proposal can't be read
	record  *storedRecord
	listed  map[int]bool // the issues in any split's record here
}

// entry is the record of the issue created for ticket n of the proposal as it reads now.
func (s *split) entry(n, issue int, id string) created {
	c := created{N: n, Issue: issue, ID: id, Tier: s.tiers}
	for _, t := range s.tickets {
		if t.N == n {
			c.By, c.LostTier = t.BlockedBy, t.lost
		}
	}
	return c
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
	s := &split{run: m.Run, tiers: m.TicketTiers}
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
// missing from it. The error is a *splitRefusal when only a person can get it further.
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
		rec = &storedRecord{splitRecord: splitRecord{Run: s.run}}
	}
	wrapRefused := func(step splitStep, ticket int, what string, err error) error {
		if !gh.IsRefused(err) {
			return err
		}
		return &splitRefusal{run: s.run, step: step, ticket: ticket, what: what, recorded: rec.id != 0, created: len(rec.Created), err: err}
	}
	stopped := false
	save := func() error {
		err := e.saveComment(ctx, repo, n, &rec.id, recordComment(rec.splitRecord, len(s.tickets), stopped))
		return wrapRefused(recordStep, 0, "save the comment that records the tickets", err)
	}
	if rec.Creating != 0 {
		if sub, ok := e.unrecorded(parent.SubIssues, rec.at, s.listed); ok {
			rec.Created = append(rec.Created, s.entry(rec.Creating, sub.Number, sub.ID))
			rec.Creating = 0
			if err := save(); err != nil {
				return err
			}
		}
	}
	var ns []int
	for _, t := range s.tickets {
		ns = append(ns, t.N)
	}
	err = rec.createAll(ns, creation{
		create: func(i int) (created, error) {
			t := s.tickets[i]
			id, number, err := e.GitHub.CreateSubIssue(ctx, parent, t.Title, t.description())
			return s.entry(t.N, number, id),
				wrapRefused(ticketStep, t.N, fmt.Sprintf("create ticket %d, \"%s\"", t.N, t.Title), err)
		},
		save: save,
		place: func(t *created) error {
			return wrapRefused(cardStep, t.N, fmt.Sprintf("put #%d in **Backlog** on the board", t.Issue), e.place(ctx, board, t))
		},
		done: func(t created) {
			e.Log.InfoContext(ctx, "created a ticket from a split", "issue", n, "ticket", t.Issue)
		},
	})
	var refused *splitRefusal
	if errors.As(err, &refused) && refused.step != recordStep {
		// No ticket is missing from the record now. If it still named one, a later
		// approval could take another of orthanc's issues here for that ticket.
		rec.Creating, stopped = 0, true
		if err := save(); gh.IsRefused(err) {
			e.Log.WarnContext(ctx, "GitHub refused to update the record of a split's tickets", "issue", n, "err", err)
		} else if err != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	for i := range rec.Created {
		t := &rec.Created[i]
		if t.Linked || len(t.By) == 0 {
			continue
		}
		if err := e.link(ctx, repo, rec.splitRecord, t); err != nil {
			return err
		}
		if err := save(); err != nil {
			return err
		}
	}
	rec.Done = true
	return save()
}

// splitStep is a step of creating a split that GitHub can refuse.
type splitStep string

const (
	ticketStep splitStep = "ticket" // creating the issue
	cardStep   splitStep = "card"   // adding its card, or setting the card's lane
	recordStep splitStep = "record" // saving the record comment
)

// splitRefusal is GitHub's answer that it won't do a step, however often it is asked.
type splitRefusal struct {
	run      string // the split's
	step     splitStep
	ticket   int    // its number in the split; 0 for recordStep
	what     string // was refused, for a comment; it can hold any text
	recorded bool   // there is a record comment
	created  int    // how many tickets exist
	err      error
}

func (r *splitRefusal) Error() string {
	return "GitHub refused a split's " + string(r.step) + ": " + r.err.Error()
}
func (r *splitRefusal) Unwrap() error { return r.err }

// comment says what was refused and how to go on. The title in it and GitHub's
// message are escaped: orthanc trusts a marker in its own comment, and either could
// hold one.
func (r *splitRefusal) comment() string {
	var b strings.Builder
	fmt.Fprintf(&b, "GitHub refused to %s: `%s`. orthanc stopped there.", escapeMarkers(r.what), escapeMarkers(refusalMessage(r.err)))
	switch {
	case !r.recorded || r.created == 0 && r.step != recordStep:
		b.WriteString(" No tickets were created.")
	case r.step == recordStep:
		b.WriteString(" That comment on this issue may lack the last ticket it created, which it looks for when you go on.")
	default:
		b.WriteString(" The tickets it has created so far are listed in its comment on this issue.")
	}
	b.WriteString("\n\nFix the cause, such as a missing permission")
	if r.step == ticketStep {
		b.WriteString(", or edit or delete the ticket in the split if its text is at fault")
	}
	b.WriteString(". Then drag the card to **Building** to go on. No ticket is created twice.")
	return b.String()
}

// refusalMessage is what GitHub said, on one line that fits in a code span.
func refusalMessage(err error) string {
	msg := err.Error()
	var he *gh.HTTPError
	var ge *gh.GraphQLError
	switch {
	case errors.As(err, &ge):
		msg = ge.Message
	case errors.As(err, &he):
		msg = strings.TrimSpace(fmt.Sprintf("HTTP %d %s", he.Status, he.Message))
	}
	return strings.Join(strings.Fields(strings.ReplaceAll(msg, "`", "'")), " ")
}

// stopSplit says what GitHub refused, once for each approval, and moves the card to
// Blocked. Moving it back to Building goes on from the record.
func (e *Engine) stopSplit(ctx context.Context, board gh.Board, c gh.Card, r *splitRefusal) error {
	n := c.Issue.Number
	e.Log.WarnContext(ctx, "GitHub refused part of a split, so its creation stops", "issue", n, "step", r.step, "ticket", r.ticket, "err", r.err)
	id := fmt.Sprintf("%s/%s/%d", approvalID(r.run, c), r.step, r.ticket)
	err := e.postOnce(ctx, c.Issue.Repo, n, "split-refused", id, r.comment())
	if gh.IsRefused(err) {
		e.Log.WarnContext(ctx, "GitHub refused the comment about a split's refusal", "issue", n, "err", err)
	} else if err != nil {
		return err
	}
	return e.move(ctx, board, c, lane.Blocked)
}

// creation is how the issues of one list are created.
type creation struct {
	// begin, if set, is called before the record says that entry n's issue is about
	// to be created, unless another was created just before it.
	begin  func(n int) error
	create func(i int) (created, error) // the issue of the i-th entry given
	save   func() error                 // writes the record
	place  func(*created) error
	done   func(created)
}

// createAll creates the issues of the entries numbered ns that r lacks, in order,
// and puts each one's card in Backlog. The record is saved before each issue is
// created and again after it.
func (r *progress) createAll(ns []int, c creation) error {
	for i := range r.Created {
		if err := c.place(&r.Created[i]); err != nil {
			return err
		}
	}
	for i, n := range ns {
		if r.has(n) {
			continue
		}
		if r.Creating != n {
			if c.begin != nil {
				if err := c.begin(n); err != nil {
					return err
				}
			}
			r.Creating = n
			if err := c.save(); err != nil {
				return err
			}
		}
		t, err := c.create(i)
		if err != nil {
			return err
		}
		r.Created = append(r.Created, t)
		r.Creating = 0
		for _, next := range ns[i+1:] {
			if !r.has(next) {
				r.Creating = next
				break
			}
		}
		if err := c.save(); err != nil {
			return err
		}
		if err := c.place(&r.Created[len(r.Created)-1]); err != nil {
			return err
		}
		c.done(t)
	}
	r.Creating = 0
	return nil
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
		return e.isSelf(sub.Author) && !sub.CreatedAt.Before(since) && !listed[sub.Number]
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

// saveComment writes body to the comment id on issue or PR n, or to a new one while
// id is 0.
func (e *Engine) saveComment(ctx context.Context, repo string, n int, id *int64, body string) error {
	if *id != 0 {
		return e.GitHub.UpdateComment(ctx, repo, *id, body)
	}
	made, err := e.GitHub.CreateComment(ctx, repo, n, body)
	if err == nil {
		*id = made
	}
	return err
}

// recordComment renders a record: a list of the new issues, and its marker. stopped
// says that GitHub refused a step, so nothing goes on until a person acts.
func recordComment(r splitRecord, total int, stopped bool) string {
	var b strings.Builder
	switch {
	case r.Done:
		b.WriteString("Created these tickets from the approved split, in the order to build them. They are in **Backlog**, and each one's description is its plan: drag it to **Building** to build it.\n\n")
	case stopped:
		fmt.Fprintf(&b, "orthanc stopped creating the tickets from the approved split, because GitHub refused a step: %d of %d created. Another comment here says what was refused. Drag the card to **Building** to go on from there.\n\n", len(r.Created), total)
	default:
		fmt.Fprintf(&b, "Creating the tickets from the approved split: %d of %d so far.\n\n", len(r.Created), total)
	}
	for _, t := range r.Created {
		fmt.Fprintf(&b, "- #%d\n", t.Issue)
	}
	if r.Done {
		b.WriteString(skippedLinks(r) + lostTiers(r))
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

// lostTiers lists the tickets whose tier line an edit of the split left unreadable,
// or "" when there are none.
func lostTiers(r splitRecord) string {
	var b strings.Builder
	for _, t := range r.Created {
		switch {
		case t.LostTier == nil:
		case t.LostTier.Said == "":
			fmt.Fprintf(&b, "- #%d: the line was gone\n", t.Issue)
		default:
			fmt.Fprintf(&b, "- #%d: the line said `%s`\n", t.Issue, t.LostTier.Said)
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return "\nThese tickets' \"Build tier:\" lines couldn't be read in the split, so orthanc made them `normal`. To change one, edit the line at the top of the ticket's description:\n\n" + b.String()
}

// approvalID names one approval of run's split: the card's last move.
func approvalID(run string, c gh.Card) string {
	if c.LastMove == nil {
		return run
	}
	return run + "@" + strconv.FormatInt(c.LastMove.At.Unix(), 10)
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
	return e.postOnce(ctx, c.Issue.Repo, c.Issue.Number, "split-problem", approvalID(s.run, c), fmt.Sprintf(
		"No tickets were created, because orthanc can't read the split as it was edited: %s.\n\nFix the comment and drag the card to **Building** again, or drag it to **Planning** for a new split.",
		escapeMarkers(s.problem.Error())))
}

// wrote reports whether orthanc created the issue, which it does only for a split
// that an allowlisted person approved, or a retro's proposal that one merged. So
// its text may reach a run. That doesn't make it a plan: see planFor. No edit to the
// issue changes its author.
func (e *Engine) wrote(is gh.Issue) bool { return e.isSelf(is.Author) }

// approvedPlan is what an issue is built from.
type approvedPlan struct {
	text        string    // without the tier line; empty if there is no plan
	tier        tier.Tier // Normal if there is no plan
	tierProblem string    // why the tier line couldn't be read, for a comment
}

// planFor returns the plan to build an issue from: orthanc's plan comment, else a
// ticket's description, which was approved with the split.
func (e *Engine) planFor(ctx context.Context, is gh.Issue, comments []gh.Comment) (approvedPlan, bool, error) {
	if text, ok := e.plan(comments); ok {
		t, problem, _ := e.planTier(comments)
		return approvedPlan{text: text, tier: t, tierProblem: problem}, true, nil
	}
	p := approvedPlan{tier: tier.Normal}
	if !e.wrote(is) {
		return p, false, nil
	}
	ticket, ok, err := e.ticketRecord(ctx, is)
	if err != nil {
		return p, false, fmt.Errorf("look for the split that the issue came from: %w", err)
	}
	if !ok {
		return p, false, nil
	}
	// GitHub's web editor can save a description with CRLF line endings.
	p.text = strings.ReplaceAll(is.Body, "\r\n", "\n")
	if ticket.Tier {
		p.tier, p.tierProblem, p.text = readTier(p.text, `The "Build tier:" line at the top of the description`)
	}
	p.text = strings.TrimSpace(p.text)
	return p, p.text != "", nil
}

// ticketRecord finds the issue in a split's record on its parent. That record is
// the only proof that a person approved the description as a plan: nothing on the
// issue itself is, because an issue from a retro could copy it or lose it.
func (e *Engine) ticketRecord(ctx context.Context, is gh.Issue) (created, bool, error) {
	parent, err := e.GitHub.ParentOf(ctx, is.Repo, is.Number)
	if err != nil || parent == 0 {
		return created{}, false, err
	}
	comments, err := e.GitHub.Comments(ctx, is.Repo, parent)
	if err != nil {
		return created{}, false, err
	}
	records, err := e.records(comments)
	if err != nil {
		return created{}, false, err
	}
	for _, r := range records {
		for _, t := range r.Created {
			if t.Issue == is.Number {
				return t, true, nil
			}
		}
	}
	return created{}, false, nil
}
