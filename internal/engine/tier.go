package engine

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/tier"
)

// A plan names the tier of its build in a line of the plan comment, which a
// person can edit. Each ticket of a split has such a line too, which goes on into
// the ticket's description. See docs/decisions.md, "The plan picks the build's tier".

// The most characters of the agent's own text in the tier line.
const (
	maxTierName   = 40
	maxTierReason = 300
)

// maxLostTier is the most characters to quote of a ticket's tier line that names no tier.
const maxLostTier = 100

const tierLabel = "**Build tier:** "

// tierLine is the line that shows the tier of a plan, or of a ticket's.
func tierLine(named, reason string) string {
	t, ok := tier.Parse(named)
	name := oneLine(named, maxTierName)
	switch {
	case name == "":
		return tierLabel + "normal. The plan didn't name one."
	case !ok:
		return fmt.Sprintf("%snormal. The plan asked for `%s`, which isn't a tier.", tierLabel, inCode(name))
	}
	return strings.TrimSpace(fmt.Sprintf("%s%s. %s", tierLabel, t, oneLine(reason, maxTierReason)))
}

// inCode makes text fit in a code span.
func inCode(s string) string { return strings.ReplaceAll(s, "`", "'") }

// lostTier says that an edit of the split left a ticket's tier unreadable.
type lostTier struct {
	Said string `json:"said,omitempty"` // the line, fit for a code span; empty if it was gone
}

// ticketTierLine is the tier line for a ticket's description, given the split's line,
// which is empty if it is gone, and the word it names as the tier. The result always
// names a tier: if an edit broke the split's line, it is normal and quotes that line.
func ticketTierLine(line, word string) (string, *lostTier) {
	if line == "" {
		return tierLabel + "normal. The split's line was gone.", &lostTier{}
	}
	if _, known := tier.Parse(word); known {
		return line, nil
	}
	lost := &lostTier{Said: inCode(oneLine(line, maxLostTier))}
	return fmt.Sprintf("%snormal. The split's line didn't name a tier. It said `%s`", tierLabel, lost.Said), lost
}

// oneLine puts the agent's text on one line of at most limit characters, without
// a marker.
func oneLine(s string, limit int) string {
	text := []rune(strings.Join(strings.Fields(s), " "))
	if len(text) > limit {
		text = append(text[:limit-1], '…')
	}
	return escapeMarkers(string(text))
}

// tierLineRE matches the tier line and takes the word after its label. A person
// may have changed the line's formatting, but struck-out text is no tier.
var tierLineRE = regexp.MustCompile(`(?i)^(?:[-+*][ \t]+)?[*_]*build[ \t]+tier(?:[^\pL\pN~]+([\pL\pN-]+))?(?:[^\pL\pN].*)?$`)

// cutTierLine takes the tier line off a plan's text, such as what is below the plan
// comment's header. word is what it names as the tier. Only the first text there can
// be the line, so that a plan can say "Build tier:" further down.
func cutTierLine(text string) (line, word, rest string, ok bool) {
	first, rest, _ := strings.Cut(strings.TrimLeft(text, " \t\n"), "\n")
	line = strings.TrimSpace(first)
	m := tierLineRE.FindStringSubmatch(line)
	if m == nil {
		return "", "", text, false
	}
	return line, m[1], rest, true
}

// readTier takes the tier line off a plan's text and returns the tier it names. If
// it can't be read, the tier is Normal and problem says why. where names the line.
func readTier(text, where string) (t tier.Tier, problem, rest string) {
	_, word, rest, ok := cutTierLine(text)
	if !ok {
		return tier.Normal, where + " is gone, so this counts as normal.", rest
	}
	if t, known := tier.Parse(word); known {
		return t, "", rest
	}
	return tier.Normal, where + " doesn't name a tier, so this counts as normal.", rest
}

// planTier returns the tier that the current plan's comment names as it reads now.
// It is Normal, with ok false, if orthanc wrote no tier there. If it did and the
// line can't be read any more, it is Normal and problem says why.
func (e *Engine) planTier(comments []gh.Comment) (t tier.Tier, problem string, ok bool) {
	c, m, found := e.planComment(comments)
	if !found || !m.Tier {
		return tier.Normal, "", false
	}
	t, problem, _ = readTier(planBody(c), `The plan's "Build tier:" line`)
	return t, problem, true
}

// currentTier is what a new Planning run is told of the current plan's tier. lost
// means that an edit left the line unreadable: the new plan replaces it, so only
// that run can still say so. The tier is empty if nobody chose one.
func (e *Engine) currentTier(comments []gh.Comment) (t tier.Tier, lost bool) {
	t, problem, ok := e.planTier(comments)
	_, m, _ := e.planComment(comments)
	switch {
	case !ok, problem == "" && t == tier.Normal && m.TierUnnamed:
		return "", false
	case problem != "":
		return "", true
	}
	return t, false
}

// namesTier reports whether a plan's result names a tier.
func namesTier(r *agentrun.Result) bool {
	_, ok := tier.Parse(r.Tier)
	return ok
}

// buildTier is the tier of one build.
type buildTier struct {
	plan, run tier.Tier // what the plan chose, and what the build runs at
	about     string    // what to say of it when the build starts
}

// buildTierOf works out the tier of the build of p that is about to start. Nothing
// is carried over from the run before: its Job may be gone already.
func (e *Engine) buildTierOf(c gh.Card, p approvedPlan, comments []gh.Comment) buildTier {
	t := p.tier
	b := buildTier{plan: t, run: t, about: fmt.Sprintf("Build tier: %s.", t)}
	if e.retriedSince(c, lane.Building, "", comments) {
		b.run = t.Up()
		b.about = fmt.Sprintf("Build tier: %s, one up from %s because an earlier run failed.", b.run, t)
		if b.run == t {
			b.about = fmt.Sprintf("Build tier: %s. An earlier run failed, but there is no higher tier.", t)
		}
	}
	b.about += prefixed(" ", p.tierProblem)
	return b
}

// tiers is what each tier runs on.
func (e *Engine) tiers() tier.Settings {
	if e.Tiers != nil {
		return e.Tiers
	}
	return tier.Defaults()
}
