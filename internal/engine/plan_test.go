package engine_test

import (
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/lane"
)

// wantPlan moves the card to l and checks the plan.md its next run is given.
func (w *world) wantPlan(l lane.Lane, want string) {
	w.t.Helper()
	before := len(w.runs.launched)
	w.at(l, "petebeegle")
	w.poll()
	if len(w.runs.launched) != before+1 {
		w.t.Fatalf("the move to %s launched %d runs, want 1", l, len(w.runs.launched)-before)
	}
	if got := w.runs.launched[before].Context["plan.md"]; got != want {
		w.t.Errorf("the %s run's plan.md =\n%q\nwant\n%q", l, got, want)
	}
}

// Every plan here is posted below a tier line, which no run may see.
func TestAPostedPlanReachesTheNextRunWhole(t *testing.T) {
	plans := map[string]string{
		"a rule":                "## Goal\n\nDo it.\n\n---\n\n## Files\n\n- a.go",
		"several rules":         "One.\n\n---\n\nTwo.\n\n---\n\nThree.",
		"an underlined heading": "Goal\n---\nDo it.\n\nFiles\n---\n- a.go",
		"front matter":          "Write this page:\n\n```yaml\n---\ntitle: Lanes\n---\n```\n\nThen link it.",
		"a rule at the end":     "Do it.\n\n---",
		"the footer mid-plan":   "Today it ends:\n\n---\nTo change it, comment and drag the card back to **Planning**. To approve it, drag the card to **Building**.\n\n[Logs](https://example.com)\n\nReword that.",
		"the footer at the end": "Post this:\n\n---\nTo change it, comment and drag the card back to **Planning**. To approve it, drag the card to **Building**.\n\n[Logs](https://example.com)",
		"a plan marker":         "Look for `<!-- orthanc:plan {\"run\":\"x\"} -->` in the comment.",
		"the old heading":       "## Plan\n\nDo it.",
		"a tier line":           "**Build tier:** hard. Because.\n\nDo it.\n\nBuild tier: small",
	}
	for name, plan := range plans {
		for logs, url := range map[string]string{"no logs URL": "", "a logs URL": logsTemplate} {
			for _, next := range []lane.Lane{lane.Building, lane.Planning} {
				t.Run(name+"/"+logs+"/"+string(next), func(t *testing.T) {
					w := newWorld(t)
					w.eng.LogsURL, w.eng.Namespace = url, "orthanc"
					w.at(lane.Planning, "petebeegle")
					w.poll()
					w.runs.finish("run1", outcome(agentrun.Plan, plan, false))
					w.poll()

					w.wantPlan(next, plan)
				})
			}
		}
	}
}

// Comments as orthanc has posted them, written out so that a reworded footer
// can't stop orthanc reading the ones already on GitHub.
const (
	planTop      = "**Plan** from the planning run:\n\n"
	ruledPlan    = "One.\n\n---\n\nTwo."
	footerText   = "\n\n---\nTo change it, comment and drag the card back to **Planning**. To approve it, drag the card to **Building**."
	logsURLLine  = "\n\n[Logs](https://example.com/explore?job=orthanc-7-old)"
	logsJobLine  = "\n\nLogs: Job `orthanc-7-old` in namespace `orthanc`."
	planEnd      = "\n\n<!-- orthanc:plan {\"run\":\"old\"} -->"
	noteFromEdit = "\n\nSkip the second step."
)

func TestAPlanCommentAlreadyOnTheIssueIsReadWhole(t *testing.T) {
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	tests := map[string]struct{ comment, want string }{
		"with a logs URL":     {planTop + ruledPlan + footerText + logsURLLine + planEnd, ruledPlan},
		"with a job name":     {planTop + ruledPlan + footerText + logsJobLine + planEnd, ruledPlan},
		"without a logs line": {planTop + ruledPlan + footerText + planEnd, ruledPlan},
		"old heading":         {"## Plan\n\n" + ruledPlan + footerText + planEnd, ruledPlan},

		"saved with CRLF":              {crlf(planTop + ruledPlan + footerText + logsURLLine + planEnd), ruledPlan},
		"saved with CRLF, no logs":     {crlf(planTop + ruledPlan + footerText + planEnd), ruledPlan},
		"footer deleted":               {planTop + ruledPlan + planEnd, ruledPlan},
		"note below the footer":        {planTop + ruledPlan + footerText + logsURLLine + noteFromEdit + planEnd, ruledPlan + footerText + logsURLLine + noteFromEdit},
		"note below a footer, no logs": {planTop + ruledPlan + footerText + noteFromEdit + planEnd, ruledPlan + footerText + noteFromEdit},
		"note below the marker":        {planTop + ruledPlan + planEnd + noteFromEdit, ruledPlan + "\n\n" + noteFromEdit},
	}
	for name, tt := range tests {
		for _, next := range []lane.Lane{lane.Building, lane.Planning} {
			t.Run(name+"/"+string(next), func(t *testing.T) {
				w := newWorld(t)
				w.gh.human(7, self, tt.comment)
				w.wantPlan(next, tt.want)
			})
		}
	}
}
