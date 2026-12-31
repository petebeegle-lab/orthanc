package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/marker"
)

// A retro proposes changes to repositories in its pull request's description, and
// orthanc creates issues from those for the card's repository once a person merges
// it. See docs/decisions.md, "Merging a retro creates the issues it proposes".

const proposalsHeading = "## Proposed issues"

var proposalList = newNumberedList("proposal", "###", "Proposed issue")

// proposalsEnd follows the last proposal, so that what is below isn't read as part
// of it.
type proposalsEnd struct {
	Count int `json:"count"` // how many proposals there were at first
}

var proposalsEndMarker = regexp.MustCompile(`<!-- orthanc:proposals-end .*?-->`)

// fullRepoName matches owner/name.
var fullRepoName = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)

// proposalSections renders a retro's proposals for its pull request, or "" when it
// has none. Only those for repo, the card's repository, that no issue covers get
// markers, so only they can become issues.
func proposalSections(repo string, all []agentrun.Proposal) string {
	kept, dropped := agentrun.PickProposals(all)
	var own, others, covered []string
	for _, p := range kept {
		title := strings.TrimSpace(p.Title)
		mine := strings.EqualFold(p.Repo, repo)
		switch {
		case p.CoveredBy > 0 && fullRepoName.MatchString(p.Repo):
			covered = append(covered, escapeMarkers(fmt.Sprintf("- %s#%d: %s", p.Repo, p.CoveredBy, title)))
		case p.CoveredBy > 0:
			covered = append(covered, escapeMarkers(fmt.Sprintf("- issue %d of %s: %s", p.CoveredBy, repoLabel(p.Repo), title)))
		case mine:
			own = append(own, proposalList.write(numberedEntry{n: len(own) + 1, title: title, text: strings.TrimSpace(p.Body)}))
		default:
			others = append(others, escapeMarkers(fmt.Sprintf("### %s: %s\n%s", repoLabel(p.Repo), title, strings.TrimSpace(p.Body))))
		}
	}
	var parts []string
	if len(own) > 0 {
		parts = append(parts, proposalsHeading, fmt.Sprintf("**Merging this publishes them.** Each one below becomes an issue in %s, word for word, "+
			"for anyone who can read that repository. Check that none quotes or links to this repository, "+
			"and that none names a private repository or its cards.\n"+
			"Edit or delete any of them first, but leave the hidden `orthanc:` markers of the others.", repo))
		parts = append(parts, own...)
		parts = append(parts, marker.MustEncode("proposals-end", proposalsEnd{Count: len(own)}))
	}
	if len(others) > 0 {
		parts = append(parts, "## For another repository, not created",
			"orthanc won't create these. Make the same check before you file one: that it quotes nothing from this repository, and names no private repository or its cards.")
		parts = append(parts, others...)
	}
	if len(covered) > 0 {
		parts = append(parts, "## Already tracked, not created", strings.Join(covered, "\n"))
	}
	if len(dropped) > 0 {
		parts = append(parts, fmt.Sprintf("orthanc left out %d of the %d proposals. They are in the run's logs.\n\n- %s\n", len(dropped), len(all), strings.Join(dropped, "\n- ")))
	}
	return strings.Join(parts, "\n\n")
}

// repoLabel names a proposal's repository for a person, whatever the agent wrote.
func repoLabel(name string) string {
	if fullRepoName.MatchString(name) {
		return name
	}
	name = strings.Join(strings.Fields(strings.ReplaceAll(name, "`", "")), " ")
	if name == "" {
		return "(no repository given)"
	}
	return fmt.Sprintf("(not a repository: `%s`)", strings.ToValidUTF8(name[:min(len(name), 100)], ""))
}

// hasProposals reports whether a pull request's description has, or once had,
// proposals to create. An edit can lose every marker and leave the text.
func hasProposals(body string) bool {
	if strings.Contains(body, "<!-- orthanc:proposal") {
		return true
	}
	_, below, ok := strings.Cut(body, proposalsHeading)
	if !ok {
		return false
	}
	for line := range strings.Lines(below) {
		if proposalList.headings.MatchString(strings.TrimSpace(line)) {
			return true
		}
	}
	return false
}

// proposal is one proposal as the pull request's description now has it.
type proposal struct {
	n           int
	title, body string
}

// readProposals reads the proposals back as a person may have edited them. None
// means that they deleted every one. The error says what can't be read, for a
// comment.
func readProposals(body string) ([]proposal, error) {
	// GitHub's web editor can save a description with CRLF line endings.
	body = strings.ReplaceAll(body, "\r\n", "\n")
	at := proposalsEndMarker.FindStringIndex(body)
	var end proposalsEnd
	if at != nil {
		if ok, err := marker.Decode(body[at[0]:at[1]], "proposals-end", &end); !ok || err != nil {
			at = nil
		}
	}
	if at == nil {
		return nil, errors.New("the hidden `orthanc:proposals-end` marker after the last proposed issue is gone or can't be read, so orthanc can't tell where that one ends")
	}
	_, entries, err := proposalList.read(body[:at[0]], end.Count)
	if err != nil {
		return nil, err
	}
	var out []proposal
	for _, en := range entries {
		p := proposal{n: en.n, title: showMarkers(en.title), body: showMarkers(strings.TrimSpace(en.text))}
		if err := (agentrun.Ticket{Title: p.title, Body: p.body}).Validate(); err != nil {
			return nil, fmt.Errorf("proposed issue %d can't be used: %w", en.n, err)
		}
		out = append(out, p)
	}
	if len(out) > agentrun.MaxProposals {
		return nil, fmt.Errorf("it has %d proposed issues, over the limit of %d", len(out), agentrun.MaxProposals)
	}
	return out, nil
}

// proposalRecord is orthanc's record of what it created from a merged retro. It is
// in a comment of its own on the pull request: the card can be public, and the
// context repository isn't.
type proposalRecord struct {
	progress
	// After is the newest number in the card's repository before the issue of
	// Creating. If that issue exists, its number is higher.
	After int `json:"after,omitempty"`
}

// mergedRetro is a merged retro's pull request with proposals not yet dealt with.
type mergedRetro struct {
	gh.PR
	repo  string // the card's
	issue int
	rec   proposalRecord
	id    int64 // the comment that holds rec, 0 if there is none
	// unsaved is set while GitHub may hold another record than rec.
	unsaved bool
	handled bool
}

// unresolved reports whether an issue may exist that GitHub's record lacks.
func (m *mergedRetro) unresolved() bool { return m.rec.Creating != 0 || m.unsaved }

// retroWatch is what the engine remembers of the context repository's pull
// requests, for one board. It is only a cache, so that a quiet poll costs one call.
type retroWatch struct {
	since time.Time // nothing updated before this needs another look
	// handled is the digest of each description that was dealt with. The time of the
	// update can't be used: orthanc's own comments change it.
	handled map[int][sha256.Size]byte
}

var errBadRecord = errors.New("orthanc's record on the pull request can't be read")

// createProposed creates the issues proposed by the retros whose pull request was
// merged. The context repository is on no board, so it looks for them there.
func (e *Engine) createProposed(ctx context.Context, b config.Board, board gh.Board) {
	if e.Transcripts == nil || e.RetroRepo == "" {
		return
	}
	name := fmt.Sprintf("%s#%d", b.Owner, b.Project)
	w := e.retros[name]
	if w == nil {
		w = &retroWatch{handled: map[int][sha256.Size]byte{}}
		if e.retros == nil {
			e.retros = map[string]*retroWatch{}
		}
		e.retros[name] = w
	}
	prs, err := e.GitHub.ClosedPRs(ctx, e.RetroRepo, w.since)
	if err != nil {
		e.Log.ErrorContext(ctx, "look for merged retros; will retry next poll", "repo", e.RetroRepo, "err", statusOnly(err))
		return
	}
	owed := map[string][]*mergedRetro{}
	for _, pr := range prs {
		if pr.UpdatedAt.After(w.since) {
			w.since = pr.UpdatedAt
		}
		repo, issue, ok := e.retroCard(b, pr)
		if !ok || !pr.Merged || !hasProposals(pr.Body) || w.handled[pr.Number] == sha256.Sum256([]byte(pr.Body)) {
			continue
		}
		owed[repo] = append(owed[repo], &mergedRetro{PR: pr, repo: repo, issue: issue})
	}
	for repo, ms := range owed {
		slices.SortFunc(ms, func(a, b *mergedRetro) int { return cmp.Compare(a.Number, b.Number) })
		e.createIn(ctx, board, repo, ms)
		for _, m := range ms {
			if m.handled {
				w.handled[m.Number] = sha256.Sum256([]byte(m.Body))
			} else if m.UpdatedAt.Before(w.since) {
				w.since = m.UpdatedAt
			}
		}
	}
}

// retroCard returns the card whose retro opened pr, if orthanc opened it for one on
// this board. The card comes from the branch, which editing the description can't
// change.
func (e *Engine) retroCard(b config.Board, pr gh.PR) (repo string, issue int, ok bool) {
	if !pr.ByBot || !e.isSelf(pr.Author) || !strings.EqualFold(pr.HeadRepo, e.RetroRepo) {
		return "", 0, false
	}
	for _, name := range b.Repos {
		prefix := retroBranch(name, "")
		if len(pr.Head) <= len(prefix) || !strings.EqualFold(pr.Head[:len(prefix)], prefix) {
			continue
		}
		if n, err := strconv.ParseUint(pr.Head[len(prefix):], 10, 31); err == nil {
			return b.Owner + "/" + name, int(n), true
		}
	}
	return "", 0, false
}

func retroBranch(name, issue string) string { return "orthanc/retro-" + name + "-" + issue }

// createIn deals with the merged retros of one repository, oldest first. After a
// crash an issue that no record lists is told by its number alone, so at most one
// may be unresolved in a repository, and nothing else is created until it isn't.
func (e *Engine) createIn(ctx context.Context, board gh.Board, repo string, ms []*mergedRetro) {
	failed := func(m *mergedRetro, err error) {
		if !errors.Is(err, errBadRecord) {
			err = statusOnly(err) // GitHub's message can repeat a proposal
		}
		e.Log.ErrorContext(ctx, "create the issues a retro proposed; will retry next poll", "repo", e.RetroRepo, "pr", m.Number, "issue", m.issue, "err", err)
	}
	listed := map[int]bool{}
	for _, m := range ms {
		if err := e.readRecord(ctx, m); err != nil {
			failed(m, err) // it may hold an unresolved one
			return
		}
		for _, c := range m.rec.Created {
			listed[c.Issue] = true
		}
	}
	for _, m := range ms {
		if m.rec.Creating == 0 {
			continue
		}
		if err := e.settle(ctx, m, listed); err != nil {
			failed(m, err)
			return
		}
	}
	for _, m := range ms {
		if m.handled = m.rec.Done; m.handled {
			continue
		}
		if err := e.createFrom(ctx, board, m); err != nil {
			failed(m, err)
			if m.unresolved() {
				return
			}
			continue
		}
		m.handled = true
	}
}

func (e *Engine) readRecord(ctx context.Context, m *mergedRetro) error {
	comments, err := e.GitHub.Comments(ctx, e.RetroRepo, m.Number)
	if err != nil {
		return err
	}
	for _, c := range comments {
		if !e.isSelf(c.Author) {
			continue
		}
		ok, err := marker.Decode(c.Body, "proposals", &m.rec)
		if err != nil {
			return errBadRecord // going on without it could create its issues again
		}
		if ok {
			m.id = c.ID
			return nil
		}
	}
	return nil
}

// settle finds out whether the issue that m's record says was about to be created
// exists, and records the answer. It doesn't look at the title or the description,
// which a person may have changed.
func (e *Engine) settle(ctx context.Context, m *mergedRetro, listed map[int]bool) error {
	issues, err := e.GitHub.IssuesAfter(ctx, m.repo, m.rec.After)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(issues, func(is gh.NewIssue) bool {
		return is.ByBot && e.isSelf(is.Author) && !is.HasParent && !listed[is.Number]
	})
	if i >= 0 {
		m.rec.Created = append(m.rec.Created, created{N: m.rec.Creating, Issue: issues[i].Number, ID: issues[i].ID})
		listed[issues[i].Number] = true
	}
	m.rec.Creating = 0
	return e.saveProposals(ctx, m, "")
}

func (e *Engine) saveProposals(ctx context.Context, m *mergedRetro, text string) error {
	err := e.saveComment(ctx, e.RetroRepo, m.Number, &m.id, cmp.Or(text, proposalsComment(m.repo, m.rec))+
		"\n\nDon't delete this comment: it is how orthanc knows not to create them again.\n\n"+marker.MustEncode("proposals", m.rec))
	m.unsaved = err != nil
	return err
}

// proposalsComment lists the issues created so far.
func proposalsComment(repo string, r proposalRecord) string {
	var list strings.Builder
	for _, c := range r.Created {
		fmt.Fprintf(&list, "\n- %s#%d", repo, c.Issue)
	}
	switch {
	case !r.Done:
		return fmt.Sprintf("Creating issues from the proposals in this pull request: %d so far.\n%s", len(r.Created), list.String())
	case len(r.Created) == 0:
		return "Created no issues from the proposals in this pull request."
	}
	return "Created these issues from the proposals in this pull request. They are in **Backlog**, and none has an approved plan.\n" + list.String()
}

// refusal is GitHub's answer that it won't create an issue, however often it is asked.
type refusal struct {
	n      int // the proposal
	status int
}

func (r *refusal) Error() string {
	return fmt.Sprintf("GitHub refused proposal %d: HTTP %d", r.n, r.status)
}

// refusedOr returns err, as a refusal of proposal n if it is one.
func refusedOr(n int, err error) error {
	var he *gh.HTTPError
	if gh.IsRefused(err) && errors.As(err, &he) {
		return &refusal{n: n, status: he.Status}
	}
	return err
}

// createFrom creates the issues that m proposes and its record lacks. Nil means that
// there is nothing more to do until the description changes.
func (e *Engine) createFrom(ctx context.Context, board gh.Board, m *mergedRetro) error {
	pr, err := e.GitHub.ReadPR(ctx, e.RetroRepo, m.Number)
	if err != nil {
		return err
	}
	m.Body = pr.Body
	proposals, problem := readProposals(pr.Body)
	if problem == nil && len(proposals) == 0 && m.id == 0 {
		return nil
	}
	if !e.Trust.Allows(pr.MergedBy) {
		who := "An account that GitHub doesn't name"
		if pr.MergedBy != "" {
			who = "`" + pr.MergedBy + "`"
		}
		m.rec.Done = true
		return e.saveProposals(ctx, m, who+" merged this, and isn't on orthanc's allowlist, so orthanc created no issues from the proposals. File any you want by hand.")
	}
	var ns []int
	for _, p := range proposals {
		ns = append(ns, p.n)
	}
	err = m.rec.createAll(ns, creation{
		begin: func(n int) (err error) {
			m.rec.After, err = e.GitHub.NewestIssue(ctx, m.repo)
			return refusedOr(n, err)
		},
		create: func(i int) (created, error) {
			p := proposals[i]
			id, number, err := e.GitHub.CreateIssue(ctx, m.repo, p.title, fmt.Sprintf(
				"%s\n\n---\nA retro on #%d proposed this. Nobody has approved a plan for it.", p.body, m.issue))
			if err != nil {
				return created{}, refusedOr(p.n, err)
			}
			m.rec.After = number
			return created{N: p.n, Issue: number, ID: id}, nil
		},
		save:  func() error { return e.saveProposals(ctx, m, "") },
		place: func(c *created) error { return e.place(ctx, board, c) },
		done: func(c created) {
			e.Log.InfoContext(ctx, "created an issue that a retro proposed", "issue", m.issue, "created", c.Issue)
		},
	})
	var refused *refusal
	switch {
	case errors.As(err, &refused):
		e.Log.WarnContext(ctx, "GitHub refused an issue that a retro proposed", "repo", m.repo, "issue", m.issue, "pr", m.Number, "status", refused.status)
		if err := e.sayProblem(ctx, m, fmt.Sprintf("refused-%d-%d", refused.n, refused.status), fmt.Sprintf(
			"GitHub refused to create the issue for proposed issue %d: HTTP %d. It wasn't created, and neither were any after it.\n\n"+
				"orthanc tries again when this pull request's description changes, or when it restarts. If the proposal is at fault, edit or delete it there.",
			refused.n, refused.status)); err != nil {
			return err
		}
		m.rec.Creating = 0
		return e.saveProposals(ctx, m, "")
	case err != nil && m.id == 0 && gh.IsRefused(err):
		// It can't comment there, so it can't keep a record. Nothing was created.
		e.Log.ErrorContext(ctx, "GitHub refused the record of a retro's proposals, so none is created until its pull request changes or orthanc restarts",
			"repo", e.RetroRepo, "pr", m.Number, "err", statusOnly(err))
		m.rec.Creating, m.unsaved = 0, false
		return nil
	case err != nil:
		return err
	case problem != nil:
		sum := sha256.Sum256([]byte(pr.Body))
		return e.sayProblem(ctx, m, fmt.Sprintf("%x", sum[:8]), fmt.Sprintf(
			"orthanc can't read the proposed issues as they were edited, so it creates no more of them: %s.\n\n"+
				"Fix the description of this pull request, and orthanc creates them on its next poll.", escapeMarkers(problem.Error())))
	}
	m.rec.Done = true
	return e.saveProposals(ctx, m, "")
}

// sayProblem comments on m's pull request, once for each id. If GitHub refuses the
// comment, the log has to do.
func (e *Engine) sayProblem(ctx context.Context, m *mergedRetro, id, text string) error {
	err := e.postOnce(ctx, e.RetroRepo, m.Number, "proposal-problem", id, text)
	if gh.IsRefused(err) {
		e.Log.WarnContext(ctx, "GitHub refused the comment about a retro's proposals", "repo", e.RetroRepo, "pr", m.Number, "err", statusOnly(err))
		return nil
	}
	return err
}
