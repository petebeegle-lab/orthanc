package engine

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// A build can say that checks remain after the merge. Its pull request then lists
// them and is "Part of" the issue in place of closing it. The list in the
// description, with people's edits, is the only record of them. See
// docs/decisions.md, "An issue stays open while a check remains".

const (
	checksOpen   = "<!-- orthanc:remaining-checks "
	checksEnd    = "<!-- orthanc:remaining-checks-end "
	checksFooter = "Do them after the merge, then close the issue yourself."
)

// remainingChecks returns the checks that run listed. Nil means it said nothing
// about them, and empty that none remain.
func remainingChecks(run *runner.State) []string {
	if run.Lane != lane.Building || run.Outcome == nil || run.Outcome.Result == nil ||
		run.Outcome.Result.Kind == agentrun.Question || wrongKind(run) {
		return nil
	}
	return run.Outcome.Result.RemainingChecks
}

// prText writes and reads the descriptions of an issue's pull requests.
type prText struct {
	repo  string
	issue int
}

func (p prText) closes() string { return fmt.Sprintf("Closes #%d", p.issue) }

// create is the description of a new pull request. tail is orthanc's own ending,
// with the run marker last.
func (p prText) create(summary, tail string, checks []string) string {
	summary = escapeCheckMarkers(summary)
	if len(checks) == 0 {
		return assemble("", summary, p.closes()+"\n\n"+tail)
	}
	return assemble(p.section(checks), p.keepOpen(summary), tail)
}

// update is the description body with its list replaced by checks. With no checks it
// closes the issue again, if it had a list.
func (p prText) update(body string, checks []string) string {
	s, had := findChecks(body)
	if !had {
		if len(checks) == 0 {
			return body
		}
		s.after = toLF(body)
	}
	rest, tail := splitTail(s.after)
	if len(checks) == 0 {
		if !p.closer().MatchString(s.before + "\n" + s.after) {
			tail = strings.TrimSpace(p.closes() + "\n\n" + tail)
		}
		return assemble(s.before, rest, tail)
	}
	head := joinParts(p.keepOpen(p.dropCloses(s.before)), p.section(checks))
	return assemble(head, escapeCheckMarkers(p.keepOpen(p.dropCloses(rest))), p.keepOpen(tail))
}

func (p prText) section(checks []string) string {
	return fmt.Sprintf("%s\n\n> [!IMPORTANT]\n> Part of #%d. Merging this leaves the issue open, because these checks remain:\n\n%s\n\n%s\n\n%s",
		marker.MustEncode("remaining-checks", struct{}{}), p.issue, p.list(checks), checksFooter, marker.MustEncode("remaining-checks-end", struct{}{}))
}

// copiedItem is how a check starts that was copied from an earlier list.
var copiedItem = regexp.MustCompile(`^[-*+] \[[ xX]\] `)

// list renders checks, one line each. It is safe in any comment or description.
func (p prText) list(checks []string) string {
	var lines []string
	for _, c := range checks {
		c = copiedItem.ReplaceAllString(strings.Join(strings.Fields(c), " "), "")
		lines = append(lines, "- [ ] "+escapeMarkers(p.keepOpen(c)))
	}
	return strings.Join(lines, "\n")
}

// closer matches a word that makes GitHub close an issue, followed by a reference
// to this repository. The last group is the issue's number.
func (p prText) closer() *closer {
	repo := regexp.QuoteMeta(p.repo)
	return &closer{fmt.Sprint(p.issue), regexp.MustCompile(`(?i)(^|[^\pL\pN])(close[sd]?|fix(?:e[sd])?|resolve[sd]?)([*_~]*:?[*_~]*)(\s*)([*_~\[(<]*)` +
		`((?:(?:` + repo + `)?#|GH-|https?://(?:www\.)?github\.com/` + repo + `/(?:issues|pull)/)(\d+))`)}
}

type closer struct {
	issue string
	re    *regexp.Regexp
}

func (c *closer) MatchString(s string) bool {
	for _, m := range c.re.FindAllStringSubmatch(s, -1) {
		if m[7] == c.issue {
			return true
		}
	}
	return false
}

// keepOpen puts "issue" between a closing word and this issue, so that GitHub
// doesn't act on it, even in "this does not close #7".
func (p prText) keepOpen(s string) string {
	c := p.closer()
	return c.re.ReplaceAllStringFunc(s, func(match string) string {
		m := c.re.FindStringSubmatch(match)
		if m[7] != c.issue {
			return match
		}
		if m[4] == "" {
			m[4] = " "
		}
		return m[1] + m[2] + m[3] + m[4] + "issue " + m[5] + m[6]
	})
}

// dropCloses takes out the last line that is only orthanc's "Closes #n".
func (p prText) dropCloses(s string) string {
	all := regexp.MustCompile(`(?m)^`+p.closes()+`[ \t]*$`).FindAllStringIndex(s, -1)
	if len(all) == 0 {
		return s
	}
	at := all[len(all)-1]
	return joinParts(s[:at[0]], s[at[1]:])
}

// assemble joins a description's parts. Only the summary is cut to fit.
func assemble(head, summary, tail string) string {
	room := maxPRBody - len(joinParts(head, "x", tail)) + 1
	return joinParts(head, cutToFit(summary, room), tail)
}

func joinParts(parts ...string) string {
	var kept []string
	for _, s := range parts {
		if s = strings.Trim(s, "\n"); s != "" {
			kept = append(kept, s)
		}
	}
	return strings.Join(kept, "\n\n")
}

const cutNote = "\n\n(The rest was cut to fit.)"

// cutToFit cuts s to room bytes, if it is longer, and says so. It cuts between
// words: "close #70" must not become "close #7".
func cutToFit(s string, room int) string {
	if len(s) <= room {
		return s
	}
	s = strings.ToValidUTF8(fit(s, room-len(cutNote)), "")
	if i := strings.LastIndexAny(s, " \t\n"); i >= 0 {
		s = s[:i]
	}
	return s + cutNote
}

// escapeCheckMarkers keeps an agent's text from holding a list of its own.
func escapeCheckMarkers(s string) string {
	return strings.ReplaceAll(s, "<!-- orthanc:remaining-checks", "&lt;!-- orthanc:remaining-checks")
}

// toLF undoes the line endings of GitHub's web editor.
func toLF(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// splitTail parts what orthanc put at the end of a description, the run marker and
// the logs link above it, from the rest.
func splitTail(s string) (rest, tail string) {
	i := strings.LastIndex(s, "<!-- orthanc:run ")
	if i < 0 {
		return s, ""
	}
	above := strings.TrimRight(s[:i], "\n")
	j := strings.LastIndex(above, "\n") + 1
	if strings.HasPrefix(above[j:], "[Logs](") || strings.HasPrefix(above[j:], "Logs: Job ") {
		i = j
	}
	return s[:i], s[i:]
}

// foundChecks is a description parted around its list. The three hold everything
// but the two markers.
type foundChecks struct {
	before, list, after string
	// ended is false when the end marker is gone. The list then ends where its
	// lines stop looking like one.
	ended bool
}

func findChecks(body string) (foundChecks, bool) {
	before, rest, ok := strings.Cut(toLF(body), checksOpen)
	if !ok {
		return foundChecks{}, false
	}
	if _, rest, ok = strings.Cut(rest, "-->"); !ok {
		return foundChecks{}, false
	}
	if list, after, ok := strings.Cut(rest, checksEnd); ok {
		_, after, _ = strings.Cut(after, "-->")
		return foundChecks{before, list, after, true}, true
	}
	n := listLength(rest)
	return foundChecks{before, rest[:n], rest[n:], false}, true
}

func listLength(s string) int {
	if i := strings.Index(s, checksFooter); i >= 0 {
		return i + len(checksFooter)
	}
	n := 0
	for line := range strings.SplitAfterSeq(s, "\n") {
		if t := strings.TrimSpace(line); t != "" && t[0] != '>' && line[0] != ' ' && line[0] != '\t' && !listItem.MatchString(t) {
			break
		}
		n += len(line)
	}
	return n
}

// listItem takes the tick and the text of a list item. Both can be empty.
var listItem = regexp.MustCompile(`^(?:[-*+]|\d+[.)])(?:\s+\[([ xX])\])?(?:\s+(.*))?$`)

// unticked returns the checks in a list, as people left it, that aren't ticked. A
// paragraph that a person added counts as one.
func unticked(list string) []string {
	var out []string
	cur, ticked, gap := "", false, true
	end := func() {
		if cur != "" && !ticked {
			out = append(out, cur)
		}
		cur, ticked = "", false
	}
	for line := range strings.SplitSeq(list, "\n") {
		s := strings.TrimSpace(line)
		m := listItem.FindStringSubmatch(s)
		switch {
		case s == "":
			gap = true
			continue
		case s[0] == '>' || s == checksFooter:
			end()
		case m != nil:
			end()
			cur, ticked = m[2], strings.EqualFold(m[1], "x")
		case cur != "" && (!gap || line[0] == ' ' || line[0] == '\t'):
			cur += " " + s
		default:
			end()
			cur = s
		}
		gap = false
	}
	end()
	return out
}

// listOn returns the list in the description of pr, if orthanc opened it.
func (e *Engine) listOn(pr *gh.PR) (foundChecks, bool) {
	if pr == nil || !e.isSelf(pr.Author) {
		return foundChecks{}, false
	}
	s, ok := findChecks(pr.Body)
	return s, ok && strings.TrimSpace(s.list) != ""
}

// checksContext renders the list on pr for a build, and returns pr as pr.md is to
// show it: without the list.
func (e *Engine) checksContext(pr *gh.PR) (text string, shown *gh.PR, ok bool) {
	s, ok := e.listOn(pr)
	if !ok {
		return "", pr, false
	}
	if !s.ended {
		// It can't be told for sure where the list ends, so the run gets it all.
		s.list, s.after = s.list+s.after, ""
	}
	state := pr.State
	if pr.Merged {
		state = "merged"
	}
	rest := *pr
	rest.Body = joinParts(s.before, "(The list of remaining checks was here. It is in /context/remaining-checks.md.)", s.after)
	return fmt.Sprintf("From pull request #%d (%s), as its description reads now:\n\n%s\n", pr.Number, state, escapeMarkers(strings.TrimSpace(s.list))), &rest, true
}

// updateChecks puts the checks that a run listed on its open pull request, and
// returns what to say about them, there or on the issue.
func (e *Engine) updateChecks(ctx context.Context, c gh.Card, pr *gh.PR, checks []string) (string, error) {
	if checks == nil {
		return "", nil
	}
	text := prText{c.Issue.Repo, c.Issue.Number}
	count := fmt.Sprintf("%d checks now remain", len(checks))
	switch len(checks) {
	case 0:
		count = "No checks remain"
	case 1:
		count = "1 check now remains"
	}
	count += " after the merge"
	problem := ""
	if !e.isSelf(pr.Author) {
		if len(checks) == 0 {
			return count + ".", nil
		}
		problem = fmt.Sprintf("orthanc didn't open #%d, so it left the description alone.", pr.Number)
	} else if body := text.update(pr.Body, checks); body != pr.Body {
		err := e.GitHub.UpdatePR(ctx, c.Issue.Repo, pr.Number, body)
		if err != nil && !gh.IsRefused(err) {
			return "", fmt.Errorf("list the remaining checks on #%d: %w", pr.Number, err)
		}
		if err != nil {
			e.Log.WarnContext(ctx, "GitHub refused to change the pull request's description", "issue", c.Issue.Number, "pr", pr.Number, "err", err)
			problem = fmt.Sprintf("GitHub refused to change the description of #%d.", pr.Number)
		}
	}
	switch {
	case problem == "" && len(checks) == 0:
		return count + ".", nil
	case problem == "":
		return fmt.Sprintf("%s. The description of #%d lists them.", count, pr.Number), nil
	case len(checks) == 0:
		return fmt.Sprintf("%s, but %s Before you merge, change `Part of #%d` in it to `%s`, or the issue stays open.", count, problem, text.issue, text.closes()), nil
	}
	return fmt.Sprintf("**%s, but merging #%d may close the issue.** %s\n\n%s\n\nBefore you merge, edit the description: it should list these checks, and say `Part of #%d` and not `%s`.",
		count, pr.Number, problem, text.list(checks), text.issue, text.closes()), nil
}

// checksNote lists the checks of a run whose result goes in a comment on the issue.
func checksNote(c gh.Card, run *runner.State) string {
	checks := remainingChecks(run)
	if len(checks) == 0 {
		return ""
	}
	return "It listed these checks to do after the merge. No pull request was changed to show them:\n\n" +
		prText{c.Issue.Repo, c.Issue.Number}.list(checks)
}

// openedOrTold reports whether run opened pr, or orthanc has commented with its
// result, there or on the issue.
func (e *Engine) openedOrTold(ctx context.Context, c gh.Card, pr *gh.PR, runID string) (bool, error) {
	said := []gh.Comment{{Author: pr.Author, Body: pr.Body}}
	for _, n := range []int{pr.Number, c.Issue.Number} {
		comments, err := e.GitHub.Comments(ctx, c.Issue.Repo, n)
		if err != nil {
			return false, err
		}
		said = append(said, comments...)
	}
	return slices.ContainsFunc(said, func(c gh.Comment) bool {
		var m runMarker
		return e.decodeLast(c, "run", &m) && m.ID == runID
	}), nil
}
