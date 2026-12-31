package engine

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// A Refining run proposes a description for a thin issue. See docs/decisions.md,
// "Refining proposes a description in a comment".

const refinementFooter = "---\nTo use it, drag the card to **Ready**: Planning gets this proposal, and the issue's description and people's comments win where they differ. " +
	"To drop or change part of it, say so in a comment or in the description first. " +
	"To have it rewritten, comment and drag the card back to **Refining**.\n\n" +
	"You can still copy it into the description. If you copy only part, the rest counts as dropped. " +
	"A build with no plan sees only the description and comments."

// refinementMarker opens a proposal in orthanc's comment. A refinement-end
// marker closes it.
type refinementMarker struct {
	Run string `json:"run"`
}

// markRefinement wraps a proposal in its markers. The text is escaped, so it
// can't hold a marker of its own.
func markRefinement(run *runner.State, text string) string {
	return marker.MustEncode("refinement", refinementMarker{Run: run.ID}) +
		"\n\n" + escapeMarkers(text) + "\n\n" + marker.MustEncode("refinement-end", struct{}{})
}

// lastRefinement returns the newest comment that holds a proposal orthanc
// posted. A plan can quote a proposal's marker unescaped, so a comment that ends
// with a plan's marker is not one.
func (e *Engine) lastRefinement(comments []gh.Comment) (gh.Comment, bool) {
	for _, c := range slices.Backward(comments) {
		if e.isRefinement(c) {
			return c, true
		}
	}
	return gh.Comment{}, false
}

func (e *Engine) isRefinement(c gh.Comment) bool {
	if !e.isSelf(c.Author) || endsWithPlan(c.Body) {
		return false
	}
	ok, _ := marker.Decode(c.Body, "refinement", new(refinementMarker))
	return ok
}

// refinement renders the last proposal, with the time it was posted. If an edit
// removed the end marker, all that follows is kept: an extra footer does a run no
// harm, and a missing proposal does.
func (e *Engine) refinement(comments []gh.Comment) (string, bool) {
	c, ok := e.lastRefinement(comments)
	if !ok {
		return "", false
	}
	_, text, _ := strings.Cut(c.Body, "<!-- orthanc:refinement ")
	_, text, _ = strings.Cut(text, "-->")
	text, _, _ = strings.Cut(text, "<!-- orthanc:refinement-end ")
	// GitHub's web editor can save a comment with CRLF line endings.
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	return fmt.Sprintf("Posted by an earlier Refining run at %s:\n\n%s\n", c.CreatedAt.UTC().Format(time.RFC3339), text), true
}

const (
	// maxIssues is the most issues.md may hold. It gets less when the rest of the
	// context leaves less room under runner.MaxContext.
	maxIssues = 256 << 10
	// maxDescription is the most of one issue's or milestone's description a
	// Refining run gets.
	maxDescription = 8 << 10
)

// issuesContext renders the open issues other than number self that trusted
// people opened, and those orthanc created, in at most room bytes: an index of all
// of them, then their descriptions, newest first. What doesn't fit is left out, and the index says so.
func (e *Engine) issuesContext(issues []gh.Issue, self, room int) string {
	limit := max(min(room, maxIssues), 0)
	var shown []gh.Issue
	hidden := 0
	for _, is := range issues {
		switch {
		case is.Number == self:
		case e.trusted(is.Author) || e.wrote(is):
			shown = append(shown, is)
		default:
			hidden++
		}
	}
	slices.SortFunc(shown, func(a, b gh.Issue) int { return cmp.Compare(b.Number, a.Number) })

	head := "# Other open issues\n\n"
	if len(shown) == 0 {
		head += "There are no other open issues by people on orthanc's allowlist.\n"
	}
	head += leftOut(hidden)
	if len(shown) == 0 {
		return fit(head, limit)
	}

	entries := make([]listing, len(shown))
	for i, is := range shown {
		entries[i] = issueListing(fmt.Sprintf("- #%d", is.Number), is, clip(is.Body))
	}
	return withIndex(head, entries, limit)
}

// listing is one issue in a list for an agent: its line in the index, and the
// section that holds its description, "" when there is none.
type listing struct{ line, section string }

// issueListing is the listing of an issue whose line starts with lead.
func issueListing(lead string, is gh.Issue, body string) listing {
	line := lead + ": " + is.Title
	if body == "" {
		return listing{line: line + " (no description)"}
	}
	return listing{line: line, section: fmt.Sprintf("\n# Issue #%d: %s\n\n%s\n", is.Number, is.Title, body)}
}

// withIndex renders entries in at most limit bytes: head, every line, then the
// sections that fit. The line of one that doesn't fit says so.
func withIndex(head string, entries []listing, limit int) string {
	// Start with no descriptions, and add each one that fits.
	const without = " (body left out)"
	lines := make([]string, len(entries))
	size := len(head)
	for i, en := range entries {
		lines[i] = en.line
		if en.section != "" {
			lines[i] += without
		}
		size += len(lines[i]) + 1
	}
	if size > limit {
		return cutIndex(head, lines, limit)
	}
	var bodies strings.Builder
	for i, en := range entries {
		if en.section == "" || size+len(en.section)-len(without) > limit {
			continue
		}
		size += len(en.section) - len(without)
		lines[i] = en.line
		bodies.WriteString(en.section)
	}
	return head + strings.Join(lines, "\n") + "\n" + bodies.String()
}

// cutIndex returns as many of the index's lines as fit in limit bytes, after a
// notice that says how many those are.
func cutIndex(head string, lines []string, limit int) string {
	notice := func(n int) string {
		return fmt.Sprintf("This list was cut to fit: it has the newest %d of %d issues, without their descriptions.\n\n", n, len(lines))
	}
	n, size := 0, len(head)+len(notice(len(lines)))
	for n < len(lines) && size+len(lines[n])+1 <= limit {
		size += len(lines[n]) + 1
		n++
	}
	return strings.ToValidUTF8(fit(head+notice(n)+strings.Join(lines[:n], "\n")+"\n", limit), "")
}

// milestonesContext renders the open milestones that trusted people created.
func (e *Engine) milestonesContext(milestones []gh.Milestone) string {
	var b strings.Builder
	hidden := 0
	for _, m := range milestones {
		if !e.trusted(m.Author) {
			hidden++
			continue
		}
		fmt.Fprintf(&b, "\n## %s\n\n%s\n", m.Title, cmp.Or(clip(m.Description), "(no description)"))
	}
	head := "# Open milestones\n\n"
	if b.Len() == 0 {
		head += "There are no open milestones by people on orthanc's allowlist.\n"
	}
	return head + leftOut(hidden) + b.String()
}

// leftOut says how many entries were left out because of who wrote them.
func leftOut(n int) string {
	verb := "are"
	switch n {
	case 0:
		return ""
	case 1:
		verb = "is"
	}
	return fmt.Sprintf("(%d more %s left out: only entries by people on orthanc's allowlist are shown.)\n\n", n, verb)
}

// clip trims a description and cuts it to maxDescription, saying so.
func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxDescription {
		return s
	}
	return strings.ToValidUTF8(fit(s, maxDescription), "") + "\n\n(This description was cut to fit.)"
}
