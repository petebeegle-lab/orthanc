package engine_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

func wantNone(t *testing.T, text string, unwanted ...string) {
	t.Helper()
	for _, s := range unwanted {
		if strings.Contains(text, s) {
			t.Errorf("holds %q:\n%s", s, text)
		}
	}
}

func TestACardIsRefinedAndGoesBackToBacklog(t *testing.T) {
	w := newWorld(t)
	r := w.start(lane.Refining)
	if r.Lane != lane.Refining || r.Push || r.Model != "claude-opus-5-6" || r.Effort != "medium" || r.Deadline != 45*time.Minute {
		t.Errorf("refining run = %+v", r)
	}
	wantAll(t, r.Context["issue.md"], "Please add the thing.")

	w.gh.moveErr = errors.New("no move") // so the next poll posts again
	w.end(r, agentrun.Refinement, "**Verdict: ready to plan**", lane.Refining)
	w.gh.moveErr = nil
	w.poll()

	if w.card.Lane != string(lane.Backlog) || len(w.gh.others(7)) != 1 {
		t.Fatalf("lane %q, %d comments; want Backlog and the proposal once", w.card.Lane, len(w.gh.others(7)))
	}
	wantAll(t, w.lastComment().Body, "**Verdict: ready to plan**", "drag the card to **Ready**", "drag the card back to **Refining**", "Logs",
		"Planning gets this proposal", "the rest counts as dropped", "A build with no plan sees only the description and comments")
	wantNone(t, w.lastComment().Body, "doesn't see this comment")
	w.poll()
	if len(w.runs.launched) != 1 {
		t.Errorf("the card in Backlog started another run")
	}
}

func TestAStrangersMoveToRefiningStartsNothing(t *testing.T) {
	w := newWorld(t)
	w.at(lane.Refining, "stranger")
	w.poll()
	if len(w.runs.launched) != 0 {
		t.Errorf("launched %+v", w.runs.launched)
	}
}

func TestDraggingACardOutOfRefiningCancelsTheRun(t *testing.T) {
	w := newWorld(t)
	w.start(lane.Refining)
	w.at(lane.Backlog, "petebeegle")
	w.poll()
	if len(w.runs.deleted) != 1 || w.card.Lane != string(lane.Backlog) {
		t.Errorf("deleted %v, lane %q", w.runs.deleted, w.card.Lane)
	}
	wantAll(t, w.lastComment().Body, "Stopped the refining run")
}

func TestAWrongKindOfResultIsNamedInTheFailure(t *testing.T) {
	for _, tc := range []struct {
		lane lane.Lane
		kind agentrun.Kind
	}{{lane.Refining, agentrun.Plan}, {lane.Planning, agentrun.Refinement}, {lane.Building, agentrun.Refinement}} {
		t.Run(string(tc.lane), func(t *testing.T) {
			w, m := metricsWorld(t)
			w.start(tc.lane)
			w.runs.finish("run1", outcome(tc.kind, "Misplaced text.", false))
			w.poll()
			wantAll(t, w.lastComment().Body, "a result of the wrong kind", string(tc.kind), "Retrying once")
			if len(m.finished) != 1 || m.finished[0].Outcome != "failed" {
				t.Errorf("finished = %+v, want one failed", m.finished)
			}

			w.runs.finish("run2", outcome(tc.kind, "Misplaced text.", false))
			w.poll()
			if w.card.Lane != string(lane.Blocked) || len(w.runs.launched) != 2 {
				t.Errorf("lane %q after %d runs, want Blocked after 2", w.card.Lane, len(w.runs.launched))
			}
		})
	}
	t.Run("late", func(t *testing.T) {
		w := newWorld(t)
		w.start(lane.Refining)
		w.runs.finish("run1", outcome(agentrun.Plan, "Misplaced text.", false))
		w.at(lane.Backlog, "petebeegle")
		w.poll()
		wantAll(t, w.lastComment().Body, "It failed", "wrong kind")
	})
}

func TestARefiningTimeoutPointsBackAtRefining(t *testing.T) {
	w := newWorld(t)
	w.start(lane.Refining)
	w.runs.timeOut("run1")
	w.poll()
	if w.card.Lane != string(lane.Blocked) {
		t.Errorf("lane = %q", w.card.Lane)
	}
	wantAll(t, w.lastComment().Body, "The refining run timed out", "**Refining**", "**Ready**")
	wantNone(t, w.lastComment().Body, "**Planning**")
}

// refined ends a Refining run with text as its proposal.
func (w *world) refined(text string) {
	w.t.Helper()
	w.end(w.start(lane.Refining), agentrun.Refinement, text, lane.Backlog)
}

func TestTheLastProposalReachesTheNextRefiningRun(t *testing.T) {
	w := newWorld(t)
	w.refined("The first proposal.")
	w.refined("The second proposal.\n\n1. One\n2. Two\n3. Three")
	w.lastComment().CreatedAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	w.gh.human(7, "petebeegle", "drop item 3")

	r := w.start(lane.Refining)

	want := "Posted by an earlier Refining run at 2026-01-02T03:04:05Z:\n\nThe second proposal.\n\n1. One\n2. Two\n3. Three\n"
	if got := r.Context["refinement.md"]; got != want {
		t.Errorf("refinement.md = %q, want %q", got, want)
	}
	wantAll(t, r.Context["issue.md"], "drop item 3")
	wantNone(t, r.Context["issue.md"], "second proposal")
	wantAll(t, r.Prompt, "/context/refinement.md", "are feedback on it", "the description wins", "whole revised proposal", "dropped on purpose")
}

func TestTheLastProposalReachesPlanning(t *testing.T) {
	w := newWorld(t)
	w.refined("The first proposal.")
	w.refined("The second proposal.")
	w.lastComment().CreatedAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	w.gh.human(7, "petebeegle", "drop item 3")

	r := w.start(lane.Planning)

	want := "Posted by an earlier Refining run at 2026-01-02T03:04:05Z:\n\nThe second proposal.\n"
	if got := r.Context["refinement.md"]; got != want {
		t.Errorf("refinement.md = %q, want %q", got, want)
	}
	wantAll(t, r.Context["issue.md"], "drop item 3")
	wantNone(t, r.Context["issue.md"], "second proposal")
	for _, name := range []string{"issues.md", "milestones.md"} {
		if _, ok := r.Context[name]; ok {
			t.Errorf("the Planning run was given %s", name)
		}
	}
	wantAll(t, r.Prompt, "/context/refinement.md", "Nobody has approved it", "description and people's comments win where they differ",
		"dropped on purpose", "never took up the proposal", "anything but \"ready to plan\"", "return a question",
		"The build never sees it")
	wantNone(t, r.Prompt, planOrProposal, "may be about the proposal")
}

// planOrProposal is in the Planning prompt only when a run gets both.
const planOrProposal = "may be older or newer than the proposal"

func TestPlanningIsToldHowAPlanAndAProposalRelate(t *testing.T) {
	w := newWorld(t)
	w.refined("The proposal.")
	w.end(w.start(lane.Planning), agentrun.Plan, "1. The plan.", lane.PlanReview)
	r := w.start(lane.Planning)
	wantAll(t, r.Context["refinement.md"], "The proposal.")
	wantAll(t, r.Context["plan.md"], "1. The plan.")
	wantAll(t, r.Prompt, planOrProposal, "may be about the proposal")
}

func TestPlanningHearsOfNoProposalWhenThereIsNone(t *testing.T) {
	w := newWorld(t)
	r := w.start(lane.Planning)
	noProposal(t, r)
	w.end(r, agentrun.Plan, "1. The plan.", lane.PlanReview)
	r = w.start(lane.Planning)
	noProposal(t, r)
	wantNone(t, r.Prompt, planOrProposal, "about the proposal")
}

func TestALateProposalReachesTheNextRefiningRun(t *testing.T) {
	w := newWorld(t)
	w.start(lane.Refining)
	w.runs.finish("run1", outcome(agentrun.Refinement, "A late proposal.", false))
	w.at(lane.Ready, "stranger") // starts nothing, so only the late result is handled
	w.poll()
	wantAll(t, w.lastComment().Body, "after the card moved to **Ready**")

	if got := w.start(lane.Refining).Context["refinement.md"]; !strings.HasSuffix(got, ":\n\nA late proposal.\n") {
		t.Errorf("refinement.md = %q, want the late proposal alone", got)
	}
}

func TestAProposalComesBackWhole(t *testing.T) {
	for name, text := range map[string]string{
		"rules":      "One.\n\n---\n\nTwo.\n\n---",
		"the footer": "Post:\n\n---\nTo use it, drag the card to **Ready**: Planning gets this proposal\n\nLogs: Job `x`",
		"markers": strings.Join([]string{
			marker.MustEncode("refinement-end", struct{}{}),
			marker.MustEncode("refinement", map[string]string{"run": "x"}),
			marker.MustEncode("plan", map[string]string{"run": "x"}),
			marker.MustEncode("question", map[string]string{"lane": "Refining"}),
			"After.",
		}, "\n"),
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.refined(text)
			r := w.start(lane.Refining)
			want := strings.ReplaceAll(text, "<!--", "&lt;!--")
			if got := r.Context["refinement.md"]; !strings.HasSuffix(got, "Z:\n\n"+want+"\n") {
				t.Errorf("refinement.md = %q, want it to end with %q", got, want)
			}
			noQuestion(t, r)
			if plan, ok := r.Context["plan.md"]; ok {
				t.Errorf("the proposal was read as a plan: %q", plan)
			}
		})
	}
}

func TestAnEditedProposalIsStillGiven(t *testing.T) {
	end := marker.MustEncode("refinement-end", struct{}{})
	for name, edit := range map[string]func(string) string{
		"saved with CRLF":    func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") },
		"end marker removed": func(s string) string { return strings.ReplaceAll(s, end, "") },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.refined("One.\n\nTwo.")
			before := w.lastComment().Body
			w.lastComment().Body = edit(before)
			if w.lastComment().Body == before {
				t.Fatal("the edit changed nothing")
			}
			wantAll(t, w.start(lane.Refining).Context["refinement.md"], "Z:\n\nOne.\n\nTwo.\n")
		})
	}
}

func noProposal(t *testing.T, r runner.Run) {
	t.Helper()
	if got, ok := r.Context["refinement.md"]; ok {
		t.Errorf("the %s run was given a proposal: %q", r.Lane, got)
	}
	wantNone(t, r.Prompt, "refinement.md")
}

func TestACopiedProposalCommentIsIgnored(t *testing.T) {
	for _, l := range []lane.Lane{lane.Refining, lane.Planning} {
		t.Run(string(l), func(t *testing.T) {
			w := newWorld(t)
			w.refined("The proposal.")
			body := w.lastComment().Body
			w.gh.comments[7] = nil
			w.gh.human(7, "stranger", body)
			w.gh.human(7, "petebeegle", body)

			noProposal(t, w.start(l))
		})
	}
}

// Work on orthanc itself writes plans that quote its markers. A plan isn't
// escaped, so it is told from a proposal by the marker it ends with.
func TestAProposalQuotedInAPlanIsNotAProposal(t *testing.T) {
	quoted := "Like this: " + marker.MustEncode("refinement", map[string]string{"run": "x"}) + "\nQuoted.\n" + marker.MustEncode("refinement-end", struct{}{})
	for _, l := range []lane.Lane{lane.Refining, lane.Planning} {
		t.Run(string(l), func(t *testing.T) {
			w := newWorld(t)
			w.end(w.start(lane.Planning), agentrun.Plan, quoted, lane.PlanReview)
			noProposal(t, w.start(l))

			w = newWorld(t)
			w.refined("The real one.")
			w.end(w.start(lane.Planning), agentrun.Plan, quoted, lane.PlanReview)
			got := w.start(l).Context["refinement.md"]
			wantAll(t, got, "The real one.")
			wantNone(t, got, "Quoted.")
		})
	}
}

func TestRefiningGetsAnOldPlanMarkedAsPossiblyOutOfDate(t *testing.T) {
	w := newWorld(t)
	w.end(w.start(lane.Planning), agentrun.Plan, "1. The old way.", lane.PlanReview)
	r := w.start(lane.Refining)
	if got := r.Context["plan.md"]; got != "1. The old way." {
		t.Errorf("plan.md = %q", got)
	}
	wantAll(t, r.Prompt, "/context/plan.md", "may be out of date", "never have been approved")
	noProposal(t, r)
}

func TestAFirstRefiningRunHearsOfNoOldTexts(t *testing.T) {
	r := newWorld(t).start(lane.Refining)
	noProposal(t, r)
	noQuestion(t, r)
	wantNone(t, r.Prompt, "plan.md")
}

// Nobody has approved a proposal, so it must not become a build's instructions.
func TestBuildingNeverSeesTheProposal(t *testing.T) {
	w := newWorld(t)
	w.refined("UNIQUE-PROPOSAL")
	r := w.start(lane.Building)
	noProposal(t, r)
	for name, text := range r.Context {
		if name == "issues.md" || name == "milestones.md" || strings.Contains(text, "UNIQUE-PROPOSAL") {
			t.Errorf("the Building run was given %s: %s", name, text)
		}
	}
}

func TestARefiningQuestionReachesTheNextRunUntilAProposalClosesIt(t *testing.T) {
	w := newWorld(t)
	w.end(w.start(lane.Refining), agentrun.Question, "Which thing?", lane.Blocked)
	w.gh.human(7, "petebeegle", "The second.")

	r := w.start(lane.Refining)
	wantAll(t, r.Context["question.md"], "Which thing?", "earlier Refining run")
	wantAll(t, r.Prompt, "/context/question.md", "are the answer", "don't make one up")
	w.end(r, agentrun.Refinement, "The proposal.", lane.Backlog)

	noQuestion(t, w.start(lane.Refining))
}

func other(n int, author, title, body string) gh.Issue {
	return gh.Issue{Repo: repo, Number: n, Title: title, Body: body, Author: account(author), State: "OPEN"}
}

func TestRefiningGetsTheOtherOpenIssuesAndMilestones(t *testing.T) {
	w := newWorld(t)
	w.gh.issues = []gh.Issue{
		other(3, "petebeegle", "The oldest", "Old text."),
		other(7, "petebeegle", "Add the thing", "Please add the thing."),
		other(9, "stranger", "BAD title", "BAD body"),
		other(11, namesake, "BAD namesake title", "BAD namesake body"),
		other(12, "petebeegle", "The newest", "New text."),
		other(13, "petebeegle", "Bare", ""),
	}
	w.gh.milestones = []gh.Milestone{
		{Title: "v1", Description: "The first release.", Author: account("petebeegle")},
		{Title: "BAD milestone", Description: "BAD description", Author: account("stranger")},
	}

	r := w.start(lane.Refining)

	issues := r.Context["issues.md"]
	wantAll(t, issues, "- #13: Bare (no description)\n- #12: The newest\n- #3: The oldest\n", "New text.", "Old text.", "2 more are left out")
	wantNone(t, issues, "BAD", "#7", "#9", "#11", "stranger")
	if strings.Index(issues, "New text.") > strings.Index(issues, "Old text.") {
		t.Errorf("the newest issue doesn't come first:\n%s", issues)
	}
	milestones := r.Context["milestones.md"]
	wantAll(t, milestones, "v1", "The first release.", "1 more is left out")
	wantNone(t, milestones, "BAD", "stranger")
	wantAll(t, r.Prompt, "/context/issues.md", "/context/milestones.md", "from a title alone")
}

func TestRefiningSaysSoWhenThereAreNoOtherIssuesOrMilestones(t *testing.T) {
	r := newWorld(t).start(lane.Refining)
	wantAll(t, r.Context["issues.md"], "no other open issues")
	wantAll(t, r.Context["milestones.md"], "no open milestones")
}

func TestALongIssueBodyIsCutAndSaysSo(t *testing.T) {
	w := newWorld(t)
	w.gh.issues = []gh.Issue{other(3, "petebeegle", "Long", strings.Repeat("é", 8<<10)+"END"), other(4, "petebeegle", "Short", "Short text.")}
	w.gh.milestones = []gh.Milestone{{Title: "v1", Description: strings.Repeat("m", 9<<10), Author: account("petebeegle")}}
	r := w.start(lane.Refining)
	got := r.Context["issues.md"]
	wantAll(t, got, "Short text.", "was cut to fit")
	if n := strings.Count(got, "é"); n < 4000 || n > 4096 || !utf8.ValidString(got) || strings.Contains(got, "END") {
		t.Errorf("kept %d of the body's characters, valid UTF-8 = %t; want about 8 KiB", n, utf8.ValidString(got))
	}
	if n := len(r.Context["milestones.md"]); n > 9<<10 {
		t.Errorf("milestones.md is %d bytes, want its description cut", n)
	}
}

func TestALargeBacklogIsCutToFit(t *testing.T) {
	for name, tc := range map[string]struct {
		issues, body, comment int
		max                   int
		want                  []string
		cutIndex              bool
	}{
		"many bodies": {issues: 200, body: 4 << 10, max: 256 << 10, want: []string{
			"- #1200: Issue 1200\n", "- #1001: Issue 1001 (body left out)\n", "\n# Issue #1200: Issue 1200\n"}},
		"a huge index": {issues: 20_000, body: 10, max: 256 << 10, want: []string{
			"cut to fit", "of 20000", "- #21000: Issue 21000 (body left out)\n"}, cutIndex: true},
		"little room left": {issues: 200, body: 4 << 10, comment: runner.MaxContext - 40<<10, max: 40 << 10, want: []string{
			"- #1200: Issue 1200\n", "- #1001: Issue 1001 (body left out)\n"}},
		"almost no room left": {issues: 200, body: 4 << 10, comment: runner.MaxContext - 9<<10, max: 9 << 10, want: []string{
			"# Other open issues"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.refined("KEEP-PROPOSAL")
			w.gh.human(7, "petebeegle", strings.Repeat("c", tc.comment))
			for i := range tc.issues {
				n := 1001 + i
				w.gh.issues = append(w.gh.issues, other(n, "petebeegle", fmt.Sprintf("Issue %d", n), strings.Repeat("b", tc.body)))
			}

			r := w.start(lane.Refining)

			got := r.Context["issues.md"]
			if len(got) > tc.max || contextSize(r) > runner.MaxContext {
				t.Errorf("issues.md is %d bytes (max %d), the context %d (max %d)", len(got), tc.max, contextSize(r), runner.MaxContext)
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("issues.md lacks %q; it starts:\n%s", want, got[:min(len(got), 600)])
				}
			}
			if tc.cutIndex && strings.Contains(got, "- #1001:") {
				t.Error("the index of 20000 issues was not cut")
			}
			wantAll(t, r.Context["refinement.md"], "KEEP-PROPOSAL")
		})
	}
}

func TestRefiningWaitsUntilIssuesAndMilestonesCanBeRead(t *testing.T) {
	for name, set := range map[string]func(*fakeGitHub, error){
		"issues":     func(f *fakeGitHub, err error) { f.issuesErr = err },
		"milestones": func(f *fakeGitHub, err error) { f.milestonesErr = err },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			set(w.gh, errors.New("HTTP 502"))
			w.at(lane.Refining, "petebeegle")
			w.poll()
			if len(w.runs.launched) != 0 {
				t.Fatal("started a run without them")
			}
			set(w.gh, nil)
			w.launch()
		})
	}
}

// Wording may change freely, so this checks key phrases only.
func TestTheRefiningPromptAsksForTheProposal(t *testing.T) {
	w, _ := labWorld(t, withAgents())
	wantAll(t, w.start(lane.Refining).Prompt,
		`"kind": "refinement"`, `"kind": "question"`, agentrun.ResultFile,
		"ready to plan", "already done", "covered by another issue", "conflicts with a decision",
		"**Done when**", "**To settle in the plan**", "**Needs a person**", "**Milestone**",
		"origin/main", "Cite what you find", "don't split it",
		"/context/lab/AGENTS.md", "Never quote it")
}
