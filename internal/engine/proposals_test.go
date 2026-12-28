package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/engine"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// fakePulls is the context repository's pull requests, and what was asked of them.
type fakePulls struct {
	all         []*gh.PR
	clock       int // moves on with each change, as updated_at does
	lists       int
	reads       int
	listErr     error
	createErr   error  // returned by CreateIssue
	refuseIssue string // the title of the one issue that createErr is for; "" for all
	newestErr   error  // returned by NewestIssue
	createCalls int
	otherCalls  int // to NewestIssue and IssuesAfter
	issuesIn    []string
}

func (p *fakePulls) now() time.Time {
	p.clock++
	return t0.Add(time.Duration(p.clock) * time.Second)
}

func (p *fakePulls) opened(repo string, pr gh.PR, n gh.NewPR) {
	if repo != contextRepo {
		return
	}
	pr.Author, pr.Head, pr.HeadRepo, pr.Body, pr.UpdatedAt = account(self), n.Head, repo, n.Body, p.now()
	p.all = append(p.all, &pr)
}

// touch notes that a comment changed a pull request.
func (f *fakeGitHub) touch(repo string, n int) {
	if repo != contextRepo {
		return
	}
	for _, pr := range f.pulls.all {
		if pr.Number == n {
			pr.UpdatedAt = f.pulls.now()
		}
	}
}

func (f *fakeGitHub) ClosedPRs(_ context.Context, repo string, since time.Time) ([]gh.PR, error) {
	f.pulls.lists++
	if repo != contextRepo {
		return nil, fmt.Errorf("listed %s", repo)
	}
	if f.pulls.listErr != nil {
		return nil, f.pulls.listErr
	}
	var out []gh.PR
	for _, pr := range f.pulls.all {
		if pr.State == "closed" && !pr.UpdatedAt.Before(since) {
			p := *pr
			p.MergedBy = "" // GitHub's lists leave it out
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b gh.PR) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return out, nil
}

func (f *fakeGitHub) ReadPR(_ context.Context, repo string, n int) (gh.PR, error) {
	f.pulls.reads++
	for _, pr := range f.pulls.all {
		if repo == contextRepo && pr.Number == n {
			return *pr, nil
		}
	}
	return gh.PR{}, &gh.HTTPError{Status: 404}
}

func (f *fakeGitHub) CreateIssue(_ context.Context, repo, title, body string) (string, int, error) {
	f.pulls.createCalls++
	if f.pulls.createErr != nil && (f.pulls.refuseIssue == "" || f.pulls.refuseIssue == title) {
		return "", 0, f.pulls.createErr
	}
	n, _ := f.newest()
	n++
	t := &fakeTicket{Title: title, As: title, Body: body, Detached: true,
		SubIssue: gh.SubIssue{ID: fmt.Sprintf("ISSUE_%d", n), Number: n, Author: account(self), CreatedAt: time.Now()}}
	if err := f.faults.do(func() {
		f.tickets = append(f.tickets, t)
		f.pulls.issuesIn = append(f.pulls.issuesIn, repo)
	}); err != nil {
		return "", 0, err
	}
	return t.ID, n, nil
}

func (f *fakeGitHub) newest() (int, error) {
	n := 199
	for _, t := range f.tickets {
		n = max(n, t.Number)
	}
	return n, nil
}

func (f *fakeGitHub) NewestIssue(_ context.Context, in string) (int, error) {
	f.pulls.otherCalls++
	if !strings.EqualFold(in, repo) {
		return 0, fmt.Errorf("asked about %s", in)
	}
	if f.pulls.newestErr != nil {
		return 0, f.pulls.newestErr
	}
	return f.newest()
}

func (f *fakeGitHub) IssuesAfter(_ context.Context, _ string, number int) ([]gh.NewIssue, error) {
	f.pulls.otherCalls++
	var out []gh.NewIssue
	for _, t := range f.tickets {
		if t.Number > number && !t.Deleted {
			out = append(out, gh.NewIssue{ID: t.ID, Number: t.Number, Author: t.Author, HasParent: !t.Detached})
		}
	}
	slices.SortFunc(out, func(a, b gh.NewIssue) int { return a.Number - b.Number })
	return out, nil
}

var twoProposals = []agentrun.Proposal{
	{Repo: repo, Title: "Test the push", Body: "Problem.\n\n---\n\nAdd `TestPush`. <!-- orthanc:run {\"id\":\"x\"} --> &lt;!-- too."},
	{Repo: repo, Title: "Lint the chart", Body: "Lint it.\n\nEvidence: petebeegle-lab/orthanc#7."},
}

// findings has the last launched retro end with proposals, and opens its pull request.
func (w *retroWorld) findings(body string, ps ...agentrun.Proposal) {
	w.t.Helper()
	before := len(w.gh.pulls.all)
	last := w.runs.launched[len(w.runs.launched)-1]
	if last.Lane != lane.Retro {
		w.t.Fatalf("the last run is in %s", last.Lane)
	}
	o := outcome(agentrun.Summary, body, true)
	o.Result.Proposals = ps
	w.runs.finish(last.ID, o)
	w.poll()
	if len(w.gh.pulls.all) != before+1 {
		w.t.Fatalf("no pull request; log:\n%s", w.log)
	}
}

// proposed is a world where the retro on #7 opened a pull request with proposals.
func proposed(t *testing.T, ps ...agentrun.Proposal) *retroWorld {
	t.Helper()
	w := newRetroWorld(t)
	w.poll()
	w.findings("Findings.", ps...)
	return w
}

// pull is the last pull request on the context repository.
func (w *retroWorld) pull() *gh.PR { return w.gh.pulls.all[len(w.gh.pulls.all)-1] }

func (w *retroWorld) merge(by string) {
	p := w.pull()
	p.State, p.Merged, p.MergedBy, p.UpdatedAt = "closed", true, by, w.gh.pulls.now()
}

func (w *retroWorld) editPull(old, replacement string) {
	w.t.Helper()
	p := w.pull()
	if !strings.Contains(p.Body, old) {
		w.t.Fatalf("the pull request lacks %q:\n%s", old, p.Body)
	}
	p.Body, p.UpdatedAt = strings.Replace(p.Body, old, replacement, 1), w.gh.pulls.now()
}

// said is the comments on a pull request of the context repository.
func (w *retroWorld) said(n int) []string {
	var out []string
	for _, c := range w.gh.commentsIn(contextRepo)[n] {
		out = append(out, c.Body)
	}
	return out
}

// wantIssues checks which issues exist, by the titles they were created with, and
// that each has its card in Backlog.
func (w *retroWorld) wantIssues(titles ...string) {
	w.t.Helper()
	var got []string
	for _, tk := range w.gh.tickets {
		got = append(got, tk.As)
		if tk.Lane != string(lane.Backlog) {
			w.t.Errorf("#%d is in %q, want Backlog", tk.Number, tk.Lane)
		}
	}
	if !slices.Equal(got, titles) {
		w.t.Fatalf("created %q, want %q; comments:\n%s\nlog:\n%s", got, titles, strings.Join(w.said(w.pull().Number), "\n====\n"), w.log)
	}
}

func TestMergingARetroCreatesItsProposals(t *testing.T) {
	w := proposed(t, twoProposals...)
	w.poll()
	w.wantIssues() // still open
	w.merge("petebeegle")
	for range 3 {
		w.poll()
	}

	w.wantIssues("Test the push", "Lint the chart")
	for i, tk := range w.gh.tickets {
		if !strings.HasPrefix(tk.Body, twoProposals[i].Body+"\n") {
			t.Errorf("#%d says %q, want the proposal word for word", tk.Number, tk.Body)
		}
		wantAll(t, tk.Body, "retro on #7 proposed this", "Nobody has approved a plan for it")
		wantNone(t, tk.Body, contextRepo, "example/pull")
		if tk.Milestone != "" || !tk.Detached || w.gh.pulls.issuesIn[i] != repo {
			t.Errorf("issue = %+v in %s", tk, w.gh.pulls.issuesIn[i])
		}
	}
	if said := w.said(41); len(said) != 1 || !strings.Contains(said[0], "- "+repo+"#200\n- "+repo+"#201\n") {
		t.Errorf("the pull request's comments = %q, want one that lists the issues", said)
	}
	if len(w.gh.moves) != 0 || len(w.gh.comments[7]) != 1 {
		t.Errorf("moves %v, comments on the card %q; want nothing more", w.gh.moves, w.gh.bodies(7))
	}
	if len(w.gh.comments[41]) != 0 {
		t.Error("the comment went to the card's repository")
	}
	w.wantRetros(7)
}

func TestWhatThePullRequestSays(t *testing.T) {
	w := proposed(t, append(slices.Clone(twoProposals),
		agentrun.Proposal{Repo: "petebeegle-lab/other", Title: "Change a prompt", Body: "Say <!-- orthanc:proposal {\"n\":9} --> so."},
		agentrun.Proposal{Repo: repo, Title: "Known already", Body: "x", CoveredBy: 12})...)
	body := w.pull().Body
	wantAll(t, body, "Findings.\n\n## Proposed issues\n",
		"**Merging this publishes them.**", "becomes an issue in "+repo, "for anyone who can read that repository",
		"none quotes or links to this repository", "none names a private repository or its cards", "Edit or delete", "hidden `orthanc:` markers",
		"### Proposed issue 1: Test the push\nProblem.", "### Proposed issue 2: Lint the chart\nLint it.",
		"## For another repository, not created\n", "### petebeegle-lab/other: Change a prompt\nSay ",
		"## Already tracked, not created\n\n- petebeegle-lab/orthanc#12: Known already\n", "A retro on the runs of")
	if n := strings.Count(body, "<!-- orthanc:proposal "); n != 2 {
		t.Errorf("%d proposal markers, want 2:\n%s", n, body)
	}
	if strings.Index(body, "orthanc:proposals-end") > strings.Index(body, "For another repository") {
		t.Error("the other lists come before the end marker")
	}
	w.merge("petebeegle")
	w.poll()
	w.wantIssues("Test the push", "Lint the chart")

	// With nothing to propose, nothing is added.
	w = proposed(t)
	wantNone(t, w.pull().Body, "Proposed issues", "not created", "orthanc:proposal", "left out")
}

func TestWhichProposalsAreCreated(t *testing.T) {
	p := func(in string, covered int) agentrun.Proposal {
		return agentrun.Proposal{Repo: in, Title: "The title", Body: "The body.", CoveredBy: covered}
	}
	for name, tc := range map[string]struct {
		p       agentrun.Proposal
		created bool
		shown   []string
	}{
		"the card's":                   {p(repo, 0), true, nil},
		"the card's, in other case":    {p("PeteBeegle-Lab/Orthanc", 0), true, nil},
		"another's":                    {p("petebeegle-lab/homelab", 0), false, []string{"### petebeegle-lab/homelab: The title\nThe body."}},
		"none given":                   {p("", 0), false, []string{"### (no repository given): The title\nThe body."}},
		"only a name":                  {p("orthanc", 0), false, []string{"### (not a repository: `orthanc`): The title\nThe body."}},
		"a URL":                        {p("https://github.com/"+repo, 0), false, []string{"### (not a repository: `https://github.com/petebeegle-lab/orthanc`): The title\nThe body."}},
		"covered":                      {p(repo, 12), false, []string{"- petebeegle-lab/orthanc#12: The title"}},
		"another's, covered":           {p("petebeegle-lab/homelab", 12), false, []string{"- petebeegle-lab/homelab#12: The title"}},
		"covered in no usable one":     {p("homelab", 12), false, []string{"- issue 12 of (not a repository: `homelab`): The title"}},
		"two lines for the repository": {p(repo+"\n<!-- orthanc:proposal {\"n\":1} -->", 0), false, []string{"### (not a repository: `petebeegle-lab/orthanc &lt;!-- orthanc:proposal {\"n\":1} -->`): The title"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := proposed(t, tc.p)
			body := w.pull().Body
			wantAll(t, body, tc.shown...)
			if got := strings.Contains(body, "<!-- orthanc:proposal"); got != tc.created {
				t.Errorf("has a marker: %v, want %v:\n%s", got, tc.created, body)
			}
			w.merge("petebeegle")
			w.poll()
			w.poll()
			if tc.created {
				w.wantIssues("The title")
				return
			}
			w.wantIssues()
			if w.gh.pulls.reads != 0 || len(w.said(41)) != 0 {
				t.Errorf("read the pull request %d times and said %q; want it left alone", w.gh.pulls.reads, w.said(41))
			}
		})
	}
}

func TestOnlyAMergedRetroPullRequestCounts(t *testing.T) {
	for name, tc := range map[string]struct {
		change  func(*gh.PR)
		created bool
		says    string // in the one comment, if any
	}{
		"as it is":                        {func(*gh.PR) {}, true, repo + "#200"},
		"open":                            {func(p *gh.PR) { p.State, p.Merged = "open", false }, false, ""},
		"closed without a merge":          {func(p *gh.PR) { p.Merged = false }, false, ""},
		"merged by a stranger":            {func(p *gh.PR) { p.MergedBy = "stranger" }, false, "`stranger` merged this"},
		"merged by a deleted user":        {func(p *gh.PR) { p.MergedBy = "" }, false, "isn't on orthanc's allowlist"},
		"merged by orthanc":               {func(p *gh.PR) { p.MergedBy = self }, false, "isn't on orthanc's allowlist"},
		"written by a person":             {func(p *gh.PR) { p.Author = account("petebeegle") }, false, ""},
		"by a person with the App's name": {func(p *gh.PR) { p.Author = gh.Account{Login: "orthanc-petebeegle-labs"} }, false, ""},
		"by another bot":                  {func(p *gh.PR) { p.Author = account("renovate[bot]") }, false, ""},
		"from a fork":                     {func(p *gh.PR) { p.HeadRepo = "stranger/context" }, false, ""},
		"from a deleted fork":             {func(p *gh.PR) { p.HeadRepo = "" }, false, ""},
		"on another branch":               {func(p *gh.PR) { p.Head = "orthanc/7-add-the-thing" }, false, ""},
		"for a repository off this board": {func(p *gh.PR) { p.Head = "orthanc/retro-homelab-7" }, false, ""},
		"with no issue number":            {func(p *gh.PR) { p.Head = "orthanc/retro-orthanc-x-7" }, false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			w := proposed(t, twoProposals...)
			w.merge("petebeegle")
			tc.change(w.pull())
			for range 3 {
				w.poll()
			}
			if tc.created {
				w.wantIssues("Test the push", "Lint the chart")
			} else {
				w.wantIssues()
			}
			said := w.said(41)
			if tc.says == "" && len(said) != 0 || tc.says != "" && (len(said) != 1 || !strings.Contains(said[0], tc.says)) {
				t.Errorf("said %q, want %q", said, tc.says)
			}
		})
	}
}

func TestEditsToProposalsAreHonoured(t *testing.T) {
	const second = "<!-- orthanc:proposal {\"n\":2} -->\n### Proposed issue 2: Lint the chart\nLint it.\n\nEvidence: petebeegle-lab/orthanc#7.\n"
	for name, tc := range map[string]struct {
		edit func(w *retroWorld)
		want []string
		body string // in the last issue
	}{
		"a title":               {func(w *retroWorld) { w.editPull("2: Lint the chart", "2: Lint all of it") }, []string{"Test the push", "Lint all of it"}, "Lint it."},
		"a body":                {func(w *retroWorld) { w.editPull("Lint it.", "Lint with helm.") }, []string{"Test the push", "Lint the chart"}, "Lint with helm."},
		"one deleted":           {func(w *retroWorld) { w.editPull(second, "") }, []string{"Test the push"}, "TestPush"},
		"one deleted to marker": {func(w *retroWorld) { w.editPull(strings.SplitN(second, "\n", 2)[1], "") }, []string{"Test the push"}, "TestPush"},
		"saved with CRLF":       {func(w *retroWorld) { p := w.pull(); p.Body = strings.ReplaceAll(p.Body, "\n", "\r\n") }, []string{"Test the push", "Lint the chart"}, "Lint it."},
		"all deleted": {func(w *retroWorld) {
			b := w.pull().Body
			from, to := strings.Index(b, "<!-- orthanc:proposal "), strings.Index(b, "<!-- orthanc:proposals-end")
			w.editPull(b[from:to], "")
		}, nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			w := proposed(t, twoProposals...)
			tc.edit(w)
			w.merge("petebeegle")
			w.poll()
			w.poll()
			w.wantIssues(tc.want...)
			if len(tc.want) > 0 {
				wantAll(t, w.gh.tickets[len(tc.want)-1].Body, tc.body)
			} else if len(w.said(41)) != 0 {
				t.Errorf("said %q", w.said(41))
			}
		})
	}
}

func TestAnUnreadableEditCreatesNothingUntilItIsFixed(t *testing.T) {
	for name, tc := range map[string]struct{ old, broken, says string }{
		"a lost marker":     {"<!-- orthanc:proposal {\"n\":2} -->\n", "", "proposed issue 2 has lost the hidden marker"},
		"a broken marker":   {"proposal {\"n\":2}", "proposal {n:2}", "marker of proposed issue 2 in the list can't be read"},
		"a repeated number": {"proposal {\"n\":2}", "proposal {\"n\":1}", "two proposed issues have a hidden marker with the number 1"},
		"no end marker":     {"<!-- orthanc:proposals-end {\"count\":2} -->", "", "`orthanc:proposals-end` marker"},
		"a broken end":      {"proposals-end {\"count\":2}", "proposals-end {count}", "`orthanc:proposals-end` marker"},
		"a bad heading":     {"### Proposed issue 2: Lint", "Lint", "doesn't start with a heading like `### Proposed issue 2: its title`"},
		"an empty title":    {"2: Lint the chart", "2:", "its title is empty"},
		"an empty body":     {"Lint it.\n\nEvidence: petebeegle-lab/orthanc#7.", "", "its body is empty"},
	} {
		for _, restart := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, restarts %v", name, restart), func(t *testing.T) {
				w := proposed(t, twoProposals...)
				w.one = !restart
				w.editPull(tc.old, tc.broken)
				w.merge("petebeegle")
				for range 3 {
					w.poll()
				}
				w.wantIssues()
				if said := w.said(41); len(said) != 1 || !strings.Contains(said[0], tc.says) || !strings.Contains(said[0], "Fix the description") {
					t.Fatalf("said %q, want %q once", said, tc.says)
				}
				if tc.broken != "" {
					w.editPull(tc.broken, tc.old)
				} else { // put it back where it was
					w.pull().Body = proposed(t, twoProposals...).pull().Body
					w.pull().UpdatedAt = w.gh.pulls.now()
				}
				w.poll()
				w.poll()
				w.wantIssues("Test the push", "Lint the chart")
			})
		}
	}
}

func TestEveryMarkerLostIsReported(t *testing.T) {
	w := proposed(t, twoProposals...)
	p := w.pull()
	for _, m := range []string{"<!-- orthanc:proposal {\"n\":1} -->", "<!-- orthanc:proposal {\"n\":2} -->", "<!-- orthanc:proposals-end {\"count\":2} -->"} {
		p.Body = strings.Replace(p.Body, m, "", 1)
	}
	w.merge("petebeegle")
	w.poll()
	w.wantIssues()
	if said := w.said(41); len(said) != 1 || !strings.Contains(said[0], "proposals-end") {
		t.Errorf("said %q", said)
	}
}

// recorded is the issues that the record on pull request n lists.
func (w *retroWorld) recorded(n int, done bool) []int {
	w.t.Helper()
	var out []int
	records := 0
	for _, body := range w.said(n) {
		_, js, ok := strings.Cut(body, "<!-- orthanc:proposals ")
		if !ok {
			continue
		}
		records++
		var rec struct {
			Created []struct{ Issue int }
			Done    bool
		}
		js, _, _ = strings.Cut(js, " -->")
		if err := json.Unmarshal([]byte(js), &rec); err != nil || rec.Done != done {
			w.t.Errorf("record on %d = %s, %v; want done %v", n, js, err, done)
		}
		for _, c := range rec.Created {
			out = append(out, c.Issue)
		}
	}
	if records != 1 {
		w.t.Errorf("%d records on pull request %d, want 1", records, n)
	}
	return out
}

// Every write fails in turn, before or after it took effect, with a new Engine at
// each poll and with one that goes on. A person may rewrite the new issues before
// the next poll, and a second retro may be merged at the same time.
func TestProposalsSurviveAFailureAtEveryWrite(t *testing.T) {
	// For each retro: the record, then for each of two proposals the issue, the
	// record, the card and its move; and the finished record.
	const writes = 1 + 2*4 + 1
	for _, retros := range []int{1, 2} {
		for at := 0; at <= retros*writes; at++ {
			for mode := range 8 {
				after, rewrite, one := mode&1 != 0, mode&2 != 0, mode&4 != 0
				t.Run(fmt.Sprintf("%d retros, write %d, took effect %v, rewritten %v, one Engine %v", retros, at, after, rewrite, one), func(t *testing.T) {
					w := proposed(t, twoProposals...)
					want := map[int][]string{41: {"Test the push", "Lint the chart"}}
					if retros == 2 {
						w.done(8, 60)
						w.poll()
						w.findings("More.", agentrun.Proposal{Repo: repo, Title: "Three", Body: "x"}, agentrun.Proposal{Repo: repo, Title: "Four", Body: "x"})
						w.merge("petebeegle")
						want[42] = []string{"Three", "Four"}
						w.gh.pulls.all[0].State, w.gh.pulls.all[0].Merged, w.gh.pulls.all[0].MergedBy = "closed", true, "petebeegle"
					} else {
						w.merge("petebeegle")
					}
					w.one = one
					f := &faults{at: at, after: after}
					w.gh.faults = f
					for range 4 {
						w.poll()
						if rewrite {
							each(w.gh.tickets, func(tk *fakeTicket) { tk.Title, tk.Body = "Renamed", "Replaced." })
						}
					}
					if at == 0 && f.writes != retros*writes {
						t.Fatalf("clean writes = %d, but this test covers %d", f.writes, retros*writes)
					}
					if len(w.gh.tickets) != 2*retros {
						t.Fatalf("created %d issues, want %d; log:\n%s", len(w.gh.tickets), 2*retros, w.log)
					}
					for _, tk := range w.gh.tickets {
						if tk.Lane != string(lane.Backlog) {
							t.Errorf("#%d is in %q, want Backlog", tk.Number, tk.Lane)
						}
					}
					for n, titles := range want {
						var got []string
						for _, issue := range w.recorded(n, true) {
							for _, tk := range w.gh.tickets {
								if tk.Number == issue {
									got = append(got, tk.As)
								}
							}
						}
						if !slices.Equal(got, titles) {
							t.Errorf("pull request %d records %q, want %q", n, got, titles)
						}
					}
				})
			}
		}
	}
}

// What a crash left out of the record is orthanc's newest issue with no parent.
func TestAnotherIssueIsNotTakenForAnUnrecordedProposal(t *testing.T) {
	for name, other := range map[string]fakeTicket{
		"a person's":                     {SubIssue: gh.SubIssue{Author: account("petebeegle")}, Detached: true},
		"a person's with the App's name": {SubIssue: gh.SubIssue{Author: account("orthanc-petebeegle-labs")}, Detached: true},
		"another bot's":                  {SubIssue: gh.SubIssue{Author: gh.Account{Login: "renovate", Bot: true}}, Detached: true},
		"a split's ticket":               {SubIssue: gh.SubIssue{Author: account(self)}},
	} {
		t.Run(name, func(t *testing.T) {
			w := proposed(t, twoProposals...)
			w.merge("petebeegle")
			w.gh.faults = &faults{at: 2} // the first issue isn't created
			w.poll()
			other.ID, other.Number, other.As, other.Lane = "OTHER", 250, "Other", string(lane.Backlog)
			w.gh.tickets = append(w.gh.tickets, &other)
			w.poll()
			w.poll()
			w.wantIssues("Other", "Test the push", "Lint the chart")
		})
	}
}

func TestARefusedProposalIsReportedOnceAndHoldsUpNoOther(t *testing.T) {
	for _, status := range []int{403, 404, 410, 422} {
		for _, one := range []bool{true, false} {
			t.Run(fmt.Sprintf("HTTP %d, one Engine %v", status, one), func(t *testing.T) {
				w := proposed(t, twoProposals...)
				w.merge("petebeegle")
				w.one = one
				w.gh.pulls.createErr = &gh.HTTPError{Status: status, Message: planted}
				w.poll()
				w.poll() // orthanc's own comments changed the pull request
				calls, lists := w.gh.pulls.createCalls, w.gh.pulls.lists
				for range 3 {
					w.poll()
				}
				if one && w.gh.pulls.createCalls != 1 {
					t.Errorf("tried %d times, want once (%d after two polls)", w.gh.pulls.createCalls, calls)
				}
				if w.gh.pulls.lists != lists+3 {
					t.Errorf("listed %d times in 3 polls", w.gh.pulls.lists-lists)
				}
				problems := slices.DeleteFunc(w.said(41), func(s string) bool { return strings.Contains(s, "<!-- orthanc:proposals ") })
				if len(problems) != 1 || !strings.Contains(problems[0], fmt.Sprintf("HTTP %d", status)) || !strings.Contains(problems[0], "proposed issue 1") {
					t.Errorf("said %q, want the status once", problems)
				}
				if strings.Contains(w.log.String()+strings.Join(w.said(41), ""), planted) {
					t.Error("GitHub's message got out")
				}

				// Another retro's proposals go ahead.
				w.gh.pulls.createErr = nil
				if one {
					w.done(8, 60)
					w.poll()
					w.findings("More.", agentrun.Proposal{Repo: repo, Title: "Three", Body: "x"})
					w.merge("petebeegle")
					w.poll()
					w.wantIssues("Three")
				}
				// A change to the description has the first tried again, as a restart does.
				w.gh.pulls.all[0].Body += "\n"
				w.gh.pulls.all[0].UpdatedAt = w.gh.pulls.now()
				w.poll()
				w.poll()
				if got := w.gh.titles(); !strings.HasSuffix(got, "Test the push, Lint the chart") {
					t.Errorf("created %q", got)
				}
			})
		}
	}
}

func TestARepositoryWithoutIssuesIsReportedOnce(t *testing.T) {
	w := proposed(t, twoProposals...)
	w.merge("petebeegle")
	w.gh.pulls.newestErr = &gh.HTTPError{Status: 410}
	for range 3 {
		w.poll()
	}
	if said := strings.Join(w.said(41), "\n"); strings.Count(said, "HTTP 410") != 1 {
		t.Errorf("said %q", said)
	}
	w.gh.pulls.newestErr = nil
	w.poll()
	w.wantIssues("Test the push", "Lint the chart")
}

// Without a record nothing may be created: a restart would create it again.
func TestNothingIsCreatedWithoutARecord(t *testing.T) {
	w := proposed(t, twoProposals...)
	w.merge("petebeegle")
	w.one = true
	w.gh.refuse = func(body string) error {
		if strings.Contains(body, "orthanc:proposals ") {
			return &gh.HTTPError{Status: 403, Message: planted}
		}
		return nil
	}
	for range 3 {
		w.poll()
	}
	w.wantIssues()
	if n := strings.Count(w.log.String(), "refused the record"); n != 1 || strings.Contains(w.log.String(), planted) {
		t.Errorf("logged the refusal %d times, want once:\n%s", n, w.log)
	}
	w.gh.refuse, w.engine = nil, nil // a restart
	w.poll()
	w.wantIssues("Test the push", "Lint the chart")
}

func TestABrokenRecordStopsTheRepository(t *testing.T) {
	w := proposed(t, twoProposals...)
	w.merge("petebeegle")
	w.gh.faults = &faults{at: 3} // the record of the first issue
	w.poll()
	c := &w.gh.commentsIn(contextRepo)[41][0]
	good := c.Body
	c.Body = strings.Replace(good, `"creating":1`, `"creating":`, 1)
	w.poll()
	if w.gh.titles() != "Test the push" || !strings.Contains(w.log.String(), "record on the pull request can't be read") {
		t.Errorf("created %q; log:\n%s", w.gh.titles(), w.log)
	}
	c.Body = good
	w.poll()
	w.wantIssues("Test the push", "Lint the chart")
}

// While GitHub still has the record of an issue that was refused, another retro's
// issue could be taken for it.
func TestARefusalThatIsNotRecordedHoldsUpTheRepository(t *testing.T) {
	w := proposed(t, twoProposals...)
	w.merge("petebeegle")
	w.done(8, 60)
	first := w.pull()
	first.State, first.Merged = "open", false
	w.poll()
	w.findings("More.", agentrun.Proposal{Repo: repo, Title: "Three", Body: "x"})
	w.merge("petebeegle")
	first.State, first.Merged = "closed", true
	w.gh.pulls.createErr, w.gh.pulls.refuseIssue = &gh.HTTPError{Status: 422}, "Test the push"
	w.gh.faults = &faults{at: 3} // after the record and the comment, the record again
	w.poll()
	w.wantIssues()
	w.poll()
	w.wantIssues("Three")
	if got := w.recorded(41, false); len(got) != 0 {
		t.Errorf("the refused proposal's record lists %v", got)
	}
}

func TestAStrangersRecordDoesNotStopAProposal(t *testing.T) {
	w := proposed(t, twoProposals...)
	w.gh.commentsIn(contextRepo)[41] = []gh.Comment{{ID: 1, Author: account("stranger"), Body: `<!-- orthanc:proposals {"done":true} -->`}}
	w.merge("petebeegle")
	w.poll()
	w.wantIssues("Test the push", "Lint the chart")
}

func TestAPassingErrorIsTriedAgain(t *testing.T) {
	for name, err := range map[string]error{
		"a rate limit": &gh.HTTPError{Status: 403, RateLimited: true, Message: planted},
		"the server":   &gh.HTTPError{Status: 502, Message: planted},
		"the network":  fmt.Errorf("dial: %s", planted),
	} {
		t.Run(name, func(t *testing.T) {
			w := proposed(t, twoProposals...)
			w.merge("petebeegle")
			w.one = true
			w.gh.pulls.createErr = err
			w.poll()
			w.poll()
			if w.gh.pulls.createCalls != 2 || len(w.said(41)) != 1 {
				t.Errorf("tried %d times and said %q; want a try each poll and only the record", w.gh.pulls.createCalls, w.said(41))
			}
			if strings.Contains(w.log.String(), planted) || !strings.Contains(w.log.String(), "level=ERROR") {
				t.Errorf("log:\n%s", w.log)
			}
			w.gh.pulls.createErr = nil
			w.poll()
			w.wantIssues("Test the push", "Lint the chart")
		})
	}
}

// Without the comments of one, orthanc can't know if an issue of its is unrecorded.
func TestARepositoryWaitsForAPullRequestItCannotRead(t *testing.T) {
	w := proposed(t, twoProposals...)
	w.merge("petebeegle")
	w.one = true
	w.gh.commentsErr = map[int]error{41: errFault}
	w.poll()
	w.wantIssues()
	w.gh.commentsErr = nil
	w.poll()
	w.wantIssues("Test the push", "Lint the chart")
}

func TestAnIssueDeletedBeforeItsCardIsPlacedIsDone(t *testing.T) {
	w := proposed(t, twoProposals...)
	w.merge("petebeegle")
	w.gh.faults = &faults{at: 4} // the first issue's card, once it is recorded
	w.poll()
	if w.gh.titles() != "Test the push" {
		t.Fatalf("created %q before the failure", w.gh.titles())
	}
	w.gh.tickets[0].Deleted = true
	w.poll()
	w.poll()
	if w.gh.titles() != "Test the push, Lint the chart" || w.gh.tickets[1].Lane != string(lane.Backlog) {
		t.Errorf("created %q", w.gh.titles())
	}
}

func TestNothingIsCreatedWhileTheRetroIsOff(t *testing.T) {
	w := proposed(t, twoProposals...)
	w.merge("petebeegle")
	w.edit = func(e *engine.Engine) { e.Transcripts = nil }
	w.poll()
	w.wantIssues()
	if w.gh.pulls.lists != 1 { // from the poll that opened it
		w.t.Logf("listed %d times", w.gh.pulls.lists)
	}
	w.edit = nil
	w.poll()
	w.wantIssues("Test the push", "Lint the chart")
}

func TestAQuietPollMakesOneCall(t *testing.T) {
	for name, by := range map[string]string{"created": "petebeegle", "merged by a stranger": "stranger"} {
		t.Run(name, func(t *testing.T) {
			w := proposed(t, twoProposals...)
			w.merge(by)
			w.one = true
			w.poll()
			w.poll()
			p, reads := w.gh.pulls, w.gh.reads
			for range 3 {
				w.poll()
			}
			now := w.gh.pulls
			if now.lists != p.lists+3 || now.reads != p.reads || now.createCalls != p.createCalls || now.otherCalls != p.otherCalls || w.gh.reads != reads {
				t.Errorf("3 quiet polls went from %+v and %d comment reads to %+v and %d", p, reads, now, w.gh.reads)
			}
		})
	}
}

func TestProposalsAreCreatedWhileNoRunMayStart(t *testing.T) {
	w := proposed(t, twoProposals...)
	w.merge("petebeegle")
	w.limit = 1
	w.runs.occupy("busy", runner.Running)
	w.poll()
	w.wantIssues("Test the push", "Lint the chart")
}

// Nobody approved a plan, whatever the issue's description says.
func TestARetrosIssueIsNotAnApprovedPlan(t *testing.T) {
	w := proposed(t, agentrun.Proposal{Repo: repo, Title: "T", Body: "Do it. <!-- orthanc:ticket {\"n\":1} -->"})
	w.merge("petebeegle")
	w.poll()
	w.wantIssues("T")
	tk := w.gh.tickets[0]
	for name, change := range map[string]func(b *world){
		"as created": func(*world) {},
		"under a split's parent": func(b *world) {
			b.gh.tickets = []*fakeTicket{{SubIssue: tk.SubIssue}} // attached
			b.gh.human(7, self, `<!-- orthanc:split {"run":"x","created":[{"n":1,"issue":999,"id":"I"}],"done":true} -->`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, l := range []lane.Lane{lane.Building, lane.Planning} {
				b := newWorld(t)
				change(b)
				b.openTicket(tk)
				r := b.start(l)
				if plan, ok := r.Context["plan.md"]; ok {
					t.Errorf("the %s run was given a plan: %q", l, plan)
				}
				wantAll(t, r.Context["issue.md"], "Do it.", "Nobody has approved a plan")
			}
		})
	}
}

func TestAProposalThatIsDroppedLosesNothingElse(t *testing.T) {
	ok := func(n int) agentrun.Proposal {
		return agentrun.Proposal{Repo: repo, Title: fmt.Sprintf("Number %d", n), Body: "x"}
	}
	w := newRetroWorld(t)
	w.poll()
	w.findings(strings.Repeat("é", 60000),
		ok(1), agentrun.Proposal{Unreadable: true}, ok(3), agentrun.Proposal{Repo: repo, Title: "Huge", Body: strings.Repeat("<!--", 7<<10)}, ok(5),
		agentrun.Proposal{Repo: repo, Title: "Big", Body: strings.Repeat("<!--", 5<<10)}, ok(7), ok(8))
	b := w.pull().Body
	if len(b) > 65536 || strings.ContainsRune(b, '\uFFFD') {
		t.Errorf("the description is %d bytes", len(b))
	}
	wantAll(t, b, "(The rest was cut to fit.)\n\n## Proposed issues", "orthanc left out 3 of the 8 proposals",
		"- proposal 2 couldn't be read\n", "- proposal 4 would take the text of them all over the limit of 24 KiB\n", "- proposal 8 is over the limit of 5\n", "Logs: Job")
	w.merge("petebeegle")
	w.poll()
	w.wantIssues("Number 1", "Number 3", "Number 5", "Big", "Number 7")
	if !strings.HasPrefix(w.gh.tickets[3].Body, strings.Repeat("<!--", 5<<10)) {
		t.Error("the long proposal was changed")
	}
}

func TestProposalsWithoutACommitAreCountedOnTheCard(t *testing.T) {
	w := newRetroWorld(t)
	w.poll()
	o := outcome(agentrun.Summary, planted, false)
	o.Result.Proposals = []agentrun.Proposal{{Repo: repo, Title: planted, Body: planted}, {Repo: repo, Title: planted, Body: planted}}
	w.runs.finish("run1", o)
	w.poll()
	c := w.comment(7)
	wantAll(t, c, "2 proposals", "logs", "Logs: Job `orthanc-7-run1`")
	wantNone(t, c+w.log.String(), planted)
	if len(w.gh.created) != 0 {
		t.Error("a pull request was opened with nothing on its branch")
	}
}

func TestARetroGetsTheOpenIssues(t *testing.T) {
	w := newRetroWorld(t)
	w.gh.issues = []gh.Issue{
		{Repo: repo, Number: 12, Title: "Known", Body: "It is known.", Author: account("petebeegle")},
		{Repo: repo, Number: 13, Title: "From a retro", Body: "Proposed.", Author: account(self)},
		{Repo: repo, Number: 14, Title: "INJECTION", Body: "INJECTION", Author: account("stranger")},
	}
	for i := range 400 {
		w.gh.issues = append(w.gh.issues, gh.Issue{Repo: repo, Number: 100 + i, Title: "Filler", Body: strings.Repeat("f", 8<<10), Author: account("petebeegle")})
	}
	w.gh.human(7, "petebeegle", strings.Repeat("c", runner.MaxContext-200<<10))
	w.gh.diff = strings.Repeat("+line\n", 100_000)
	w.poll()
	w.wantRetros(7)
	r := w.runs.launched[0]
	wantAll(t, r.Context["issues.md"], "- #12: Known", "- #13: From a retro")
	wantNone(t, r.Context["issues.md"], "INJECTION")
	if n, d := len(r.Context["issues.md"]), len(r.Context["pr.diff"]); n > 100<<10 || n < 50<<10 || d < 50<<10 || contextSize(r) > runner.MaxContext {
		t.Errorf("issues.md is %d bytes and pr.diff %d, of %d in all", n, d, contextSize(r))
	}

	w = newRetroWorld(t)
	w.gh.issuesErr = errFault
	w.poll()
	w.wantRetros()
	w.gh.issuesErr = nil
	w.poll()
	w.wantRetros(7)
}
