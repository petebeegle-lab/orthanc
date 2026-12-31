package engine_test

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

const checksFile = "remaining-checks.md"

// closesSeven is what GitHub acts on, as its documentation gives it.
var closesSeven = regexp.MustCompile(`(?i)\b(close[sd]?|fix(e[sd])?|resolve[sd]?):?\s+(petebeegle-lab/orthanc)?#7\b`)

// builds runs a build to its end, with these checks in its result, and returns the
// run. The card starts in Building again if it is there no longer.
func (w *world) builds(summary string, pushed bool, checks []string) runner.Run {
	w.t.Helper()
	w.at(lane.Building, "petebeegle")
	n := len(w.runs.launched)
	w.poll()
	if len(w.runs.launched) != n+1 {
		w.t.Fatalf("launched %d runs, want 1; log:\n%s", len(w.runs.launched)-n, w.log)
	}
	r := w.runs.launched[n]
	o := outcome(agentrun.Summary, summary, pushed)
	o.Result.RemainingChecks = checks
	w.runs.finish(r.ID, o)
	w.poll()
	return r
}

// thePR is the pull request from the card's branch.
func (w *world) thePR() *gh.PR {
	w.t.Helper()
	pr := w.gh.prs[prBranch]
	if pr == nil {
		w.t.Fatalf("no pull request; log:\n%s", w.log)
	}
	return pr
}

// wantOpen checks that merging a pull request with this description leaves issue 7
// open, and that it lists these checks, in order and above the rest.
func wantOpen(t *testing.T, body string, checks ...string) {
	t.Helper()
	if m := closesSeven.FindString(body); m != "" {
		t.Errorf("%q would close the issue:\n%s", m, body)
	}
	list := "\n\n- [ ] " + strings.Join(checks, "\n- [ ] ") + "\n\nDo them after the merge"
	if !strings.HasPrefix(body, "<!-- orthanc:remaining-checks {} -->\n\n> [!IMPORTANT]\n> Part of #7. ") || !strings.Contains(body, list) {
		t.Errorf("the description doesn't start with the checks %q:\n%s", checks, body)
	}
	if n := strings.Count(body, "Part of #7"); n != 1 {
		t.Errorf("%d lists, want 1:\n%s", n, body)
	}
	wantRunLast(t, body)
}

func wantRunLast(t *testing.T, body string) {
	t.Helper()
	if i := strings.LastIndex(body, "<!-- orthanc:"); i < 0 || !strings.HasPrefix(body[i:], "<!-- orthanc:run ") {
		t.Errorf("the run marker isn't the last one:\n%s", body)
	}
}

func TestABuildWithNoChecksClosesTheIssue(t *testing.T) {
	for name, checks := range map[string][]string{"says nothing": nil, "says none remain": {}} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.builds("Done. This fixes #7.", true, checks)
			want := "Done. This fixes #7.\n\nCloses #7\n\nLogs: Job `" + runner.JobName(7, "run1") + "` in namespace ``.\n\n" +
				marker.MustEncode("run", map[string]string{"id": "run1"})
			if got := w.gh.created[0].Body; got != want {
				t.Errorf("description:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestABuildWithChecksLeavesTheIssueOpen(t *testing.T) {
	w := newWorld(t)
	w.builds("Done. This does not close #7.", true, []string{"Sandbox:\n  approve a split", "- [ ] See that it says fixes: #7 <!-- orthanc:run {} -->"})
	body := w.gh.created[0].Body
	wantOpen(t, body, "Sandbox: approve a split", "See that it says fixes: issue #7 &lt;!-- orthanc:run {} -->")
	wantAll(t, body, "\n\nDone. This does not close issue #7.\n\nLogs: Job")
	if w.card.Lane != string(lane.PRReview) {
		t.Errorf("lane = %q", w.card.Lane)
	}
}

func TestClosingWordsForTheIssueAreRewritten(t *testing.T) {
	for in, want := range map[string]string{
		"close #7":                                                  "close issue #7",
		"Closes #7, closed #7 and closes#7":                         "Closes issue #7, closed issue #7 and closes issue #7",
		"FIX #7; Fixes: #7; fixed\n#7":                              "FIX issue #7; Fixes: issue #7; fixed\nissue #7",
		"resolve #7 resolves #7 resolved #7":                        "resolve issue #7 resolves issue #7 resolved issue #7",
		"_Closes #7_ and **Closes** #7":                             "_Closes issue #7_ and **Closes** issue #7",
		"closes Petebeegle-Lab/orthanc#7":                           "closes issue Petebeegle-Lab/orthanc#7",
		"closes GH-7":                                               "closes issue GH-7",
		"closes https://github.com/petebeegle-lab/orthanc/issues/7": "closes issue https://github.com/petebeegle-lab/orthanc/issues/7",
		"closes [#7](u)":                                            "closes issue [#7](u)",
		// Left alone.
		"closes #70, fixes #17, closes #8": "", "closes other/repo#7": "", "encloses #7": "", "prefix #7": "", "see #7": "",
		"closes https://github.com/other/repo/issues/7": "",
	} {
		if want == "" {
			want = in
		}
		w := newWorld(t)
		w.builds(in, true, []string{"Look."})
		_, got, _ := strings.Cut(w.gh.created[0].Body, "remaining-checks-end {} -->\n\n")
		if got, _, _ = strings.Cut(got, "\n\nLogs: "); got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
}

func TestALongSummaryIsCutToFitItsChecks(t *testing.T) {
	const limit = 65536
	for shift := range 6 { // so that a cut in the middle of "#70" would show
		w := newWorld(t)
		w.builds(strings.Repeat("x", shift)+strings.Repeat("closes #70 \u00e9 ", 7000), true, []string{"Look."})
		body := w.gh.created[0].Body
		if len(body) > limit || len(body) < limit-100 {
			t.Errorf("the description is %d bytes", len(body))
		}
		wantAll(t, body, "\n\n(The rest was cut to fit.)\n\nLogs: Job")
		wantOpen(t, body, "Look.")

		// An update that adds a list has to cut what is there.
		w.thePR().Body = strings.Repeat("y ", 32700) + "\n\nCloses #7\n\n" + marker.MustEncode("run", map[string]string{"id": "old"})
		w.builds("More.", true, []string{"Look again."})
		if n := len(w.thePR().Body); n > limit {
			t.Errorf("the updated description is %d bytes", n)
		}
		wantOpen(t, w.thePR().Body, "Look again.")
	}
}

func TestTheNextBuildIsGivenTheList(t *testing.T) {
	for state, pr := range map[string]gh.PR{"open": {State: "open"}, "merged": {State: "closed", Merged: true}, "closed": {State: "closed"}} {
		for _, crlf := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, CRLF %t", state, crlf), func(t *testing.T) {
				w := newWorld(t)
				w.builds("SUMMARY-TEXT", true, []string{"One.", "Two."})
				got := w.thePR()
				got.State, got.Merged = pr.State, pr.Merged
				got.Body = strings.Replace(got.Body, "- [ ] One.\n- [ ] Two.", "- [x] One.\n- [ ] Two, twice.", 1)
				if crlf {
					got.Body = strings.ReplaceAll(got.Body, "\n", "\r\n")
				}
				r := w.builds("Again.", true, nil)
				file := r.Context[checksFile]
				if !strings.HasPrefix(file, "From pull request #41 ("+state+")") {
					t.Errorf("the file's first line doesn't name the pull request:\n%s", file)
				}
				wantAll(t, file, "\n- [x] One.\n- [ ] Two, twice.\n")
				wantNone(t, file, "SUMMARY-TEXT", "<!--", "\r")
				wantAll(t, r.Prompt, "/context/remaining-checks.md holds the checks", "Your `remainingChecks` replaces that list", "Leave out the ticked ones")
				if state == "open" {
					wantAll(t, r.Context["pr.md"], "/context/remaining-checks.md", "> SUMMARY-TEXT")
					wantNone(t, r.Context["pr.md"], "One.", "Two", "Part of", "orthanc:remaining-checks")
				} else if _, ok := r.Context["pr.md"]; ok {
					t.Error("a pull request that isn't open is in pr.md")
				}
			})
		}
	}
}

func TestAListWithoutItsEndMarkerIsStillGiven(t *testing.T) {
	w := newWorld(t)
	w.builds("SUMMARY-TEXT", true, []string{"One.", "Two."})
	pr := w.thePR()
	pr.Body = strings.Replace(pr.Body, "<!-- orthanc:remaining-checks-end {} -->\n\n", "", 1)
	r := w.builds("Again.", true, []string{"Three."})
	wantAll(t, r.Context[checksFile], "- [ ] One.\n- [ ] Two.\n")
	wantNone(t, r.Context["pr.md"], "One.")
	wantOpen(t, pr.Body, "Three.")
	wantAll(t, pr.Body, "SUMMARY-TEXT")
	wantNone(t, pr.Body, "One.")
}

func TestWhenThereIsNoListToGive(t *testing.T) {
	section := regexp.MustCompile(`(?s)<!-- orthanc:remaining-checks .*remaining-checks-end \{\} -->\n\n`)
	for name, tc := range map[string]struct {
		summary string
		checks  []string
		change  func(pr *gh.PR)
		lane    lane.Lane
	}{
		"no list":                    {summary: "Done."},
		"markers quoted in the text": {summary: "It writes <!-- orthanc:remaining-checks {} --> x <!-- orthanc:remaining-checks-end {} -->."},
		"a person deleted the section": {summary: "Done.", checks: []string{"One."},
			change: func(pr *gh.PR) { pr.Body = section.ReplaceAllString(pr.Body, "") }},
		"a person emptied it": {summary: "Done.", checks: []string{"One."}, change: func(pr *gh.PR) {
			pr.Body = section.ReplaceAllString(pr.Body, "<!-- orthanc:remaining-checks {} -->\n<!-- orthanc:remaining-checks-end {} -->\n")
		}},
		"someone else's pull request": {summary: "Done.", checks: []string{"One."}, change: func(pr *gh.PR) { pr.Author = account("stranger") }},
		"the App's namesake":          {summary: "Done.", checks: []string{"One."}, change: func(pr *gh.PR) { pr.Author = account(namesake) }},
		"a Planning run":              {summary: "Done.", checks: []string{"One."}, lane: lane.Planning},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			first := w.builds(tc.summary, true, tc.checks)
			if tc.change != nil {
				tc.change(w.thePR())
			}
			to := tc.lane
			if to == "" {
				to = lane.Building
			}
			w.at(to, "petebeegle")
			w.poll()
			for _, r := range []runner.Run{first, w.runs.launched[1]} {
				if text, ok := r.Context[checksFile]; ok {
					t.Errorf("%s was given the list:\n%s", r.ID, text)
				}
				wantNone(t, r.Prompt, checksFile)
				wantNone(t, r.Context["pr.md"], checksFile)
			}
		})
	}
}

func TestARebuildsListReplacesTheOldOne(t *testing.T) {
	w := newWorld(t)
	w.builds("First.", true, []string{"One.", "Two."})
	listed := w.thePR().Body

	w.builds("Nothing said.", true, nil)
	if w.thePR().Body != listed || w.gh.updates != 0 {
		t.Errorf("a run that said nothing changed the description:\n%s", w.thePR().Body)
	}

	w.builds("Second.", true, []string{"Two."})
	wantOpen(t, w.thePR().Body, "Two.")
	wantAll(t, w.thePR().Body, "First.")
	wantAll(t, w.gh.comments[41][1].Body, "Second.", "1 check now remains after the merge")

	w.builds("Third.", false, []string{})
	want := "First.\n\nCloses #7\n\nLogs: Job `" + runner.JobName(7, "run1") + "` in namespace ``.\n\n" + marker.MustEncode("run", map[string]string{"id": "run1"})
	if got := w.thePR().Body; got != want {
		t.Errorf("description:\n%s\nwant:\n%s", got, want)
	}
	last := w.gh.comments[41][2].Body
	wantAll(t, last, "made no new commits", "Third.", "No checks remain after the merge")
	wantNone(t, last, "unchanged")
	if len(w.gh.created) != 1 {
		t.Errorf("opened %d pull requests", len(w.gh.created))
	}
}

func TestUpdatingADescriptionFromBefore(t *testing.T) {
	const old = "Did it. Fixes #7.\n\nCloses #7\n\n[Logs](https://logs)\n\n<!-- orthanc:run {\"id\":\"old\"} -->"
	edited := strings.Replace(old, "\n\nCloses #7\n", "\n\nPart of #7, closes #8\n", 1)
	for name, tc := range map[string]struct {
		body   string
		checks []string
		want   []string // in the rest of the description; none if it is unchanged
	}{
		"nothing said":           {old, nil, nil},
		"none remain":            {old, []string{}, nil},
		"edited, nothing said":   {edited, nil, nil},
		"edited, none remain":    {edited, []string{}, nil},
		"a check":                {old, []string{"Look."}, []string{"-->\n\nDid it. Fixes issue #7.\n\n[Logs](https://logs)\n\n<!-- orthanc:run"}},
		"a check, CRLF":          {strings.ReplaceAll(old, "\n", "\r\n"), []string{"Look."}, []string{"-->\n\nDid it. Fixes issue #7.\n\n[Logs](https://logs)\n\n<!-- orthanc:run"}},
		"a check, no run marker": {"Did it.\n\nCloses #7", []string{"Look."}, []string{"-->\n\nDid it."}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.gh.prs[prBranch] = &gh.PR{Number: 41, State: "open", Author: app, Body: tc.body}
			w.builds("More.", true, tc.checks)
			got := w.thePR().Body
			if tc.want == nil {
				if got != tc.body || w.gh.updates != 0 {
					t.Errorf("the description changed:\n%s", got)
				}
				return
			}
			wantAll(t, got, tc.want...)
			if m := closesSeven.FindString(got); m != "" || !strings.Contains(got, "- [ ] Look.") {
				t.Errorf("closes with %q:\n%s", m, got)
			}
		})
	}
	t.Run("a person's own closing line isn't doubled", func(t *testing.T) {
		w := newWorld(t)
		w.builds("First.", true, []string{"One."})
		w.thePR().Body += "\n\nResolves #7"
		w.builds("Second.", true, []string{})
		if n := len(closesSeven.FindAllString(w.thePR().Body, -1)); n != 1 {
			t.Errorf("%d closing lines:\n%s", n, w.thePR().Body)
		}
		w.builds("Third.", true, []string{"One."})
		wantOpen(t, w.thePR().Body, "One.")
	})
}

// After a merge the next pull request is a new one, and "Closes" there would close
// the issue while checks remain.
func TestANewPullRequestCarriesTheOldListOver(t *testing.T) {
	for name, tc := range map[string]struct {
		said []string
		edit [2]string
		want []string // none if it closes the issue
	}{
		"says nothing": {nil, [2]string{}, []string{"One.", "Two."}},
		"none remain":  {[]string{}, [2]string{}, nil},
		"a new list":   {[]string{"Three."}, [2]string{}, []string{"Three."}},
		"one ticked":   {nil, [2]string{"- [ ] One.", "- [x] One."}, []string{"Two."}},
		"all ticked":   {nil, [2]string{"- [ ] One.\n- [ ] Two.", "- [x] One.\n- [X] Two.\n  I looked."}, nil},
		"a person's own words": {nil, [2]string{"- [ ] One.", "* One,\n  in two lines.\n1. Another.\n\nAnd this."},
			[]string{"One, in two lines.", "Another.", "And this.", "Two."}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.builds("First.", true, []string{"One.", "Two."})
			pr := w.thePR()
			pr.State, pr.Merged = "closed", true
			pr.Body = strings.Replace(pr.Body, tc.edit[0], tc.edit[1], 1)
			before := pr.Body
			w.builds("Second.", true, tc.said)
			if len(w.gh.created) != 2 || pr.Body != before {
				t.Fatalf("created %d pull requests; the merged one:\n%s", len(w.gh.created), pr.Body)
			}
			body := w.gh.created[1].Body
			if tc.want != nil {
				wantOpen(t, body, tc.want...)
			} else if !strings.HasPrefix(body, "Second.\n\nCloses #7\n\n") {
				t.Errorf("description:\n%s", body)
			}
		})
	}
}

func TestAnUpdateThatMayWorkLaterIsRetried(t *testing.T) {
	w := newWorld(t)
	w.builds("First.", true, nil)
	w.gh.updateErr = errors.New("HTTP 502")
	w.builds("Second.", true, []string{"Look."})
	if len(w.gh.comments[41]) != 0 || w.card.Lane != string(lane.Building) {
		t.Fatalf("went on after the error: lane %q, comments:\n%s", w.card.Lane, w.gh.bodies(41))
	}
	w.gh.updateErr = nil
	w.poll()
	wantOpen(t, w.thePR().Body, "Look.")
	if len(w.gh.comments[41]) != 1 || w.card.Lane != string(lane.PRReview) {
		t.Errorf("lane %q, comments:\n%s", w.card.Lane, w.gh.bodies(41))
	}
}

// The poll after a failed move repeats the post. By then a person may have ticked a
// check.
func TestAFailedMoveDoesNotUndoATick(t *testing.T) {
	for _, first := range []bool{true, false} {
		t.Run(fmt.Sprintf("the run opened it: %t", first), func(t *testing.T) {
			w := newWorld(t)
			if !first {
				w.builds("First.", true, nil)
			}
			w.gh.moveErr = errors.New("GitHub is down")
			w.builds("Quotes "+marker.MustEncode("run", map[string]string{"id": "x"}), true, []string{"One."})
			pr := w.thePR()
			pr.Body = strings.Replace(pr.Body, "- [ ] One.", "- [x] One.", 1)
			comments := len(w.gh.comments[41])
			w.gh.moveErr = nil
			w.poll()
			wantAll(t, pr.Body, "- [x] One.")
			if len(w.gh.comments[41]) != comments || w.card.Lane != string(lane.PRReview) {
				t.Errorf("lane %q, comments:\n%s", w.card.Lane, w.gh.bodies(41))
			}
		})
	}
}

func TestADescriptionThatCannotBeChangedGetsAWarning(t *testing.T) {
	refused := func(w *world) {
		w.gh.updateErr = &gh.HTTPError{Status: 403, Message: "Resource not accessible by integration"}
	}
	person := func(w *world) { w.thePR().Author = account("petebeegle") }
	for name, tc := range map[string]struct {
		first, checks []string
		set           func(w *world)
		want          []string
		unwanted      string
	}{
		"refused":                  {nil, []string{"Look at <!-- this."}, refused, []string{"merging #41 may close the issue", "GitHub refused", "- [ ] Look at &lt;!-- this.", "`Part of #7`"}, "Look at <!--"},
		"refused, none remain":     {[]string{"One."}, []string{}, refused, []string{"No checks remain", "GitHub refused", "`Closes #7`"}, "may close"},
		"a person's":               {nil, []string{"Look."}, person, []string{"merging #41 may close the issue", "didn't open #41", "- [ ] Look."}, "refused"},
		"a person's, none remain":  {nil, []string{}, person, []string{"No checks remain after the merge."}, "didn't open"},
		"a person's, nothing said": {nil, nil, person, []string{"Second."}, "remain"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.builds("First.", true, tc.first)
			before := w.thePR().Body
			tc.set(w)
			w.builds("Second.", true, tc.checks)
			w.poll()
			if w.thePR().Body != before || w.card.Lane != string(lane.PRReview) || len(w.gh.comments[41]) != 1 {
				t.Fatalf("lane %q, comments:\n%s\ndescription:\n%s", w.card.Lane, w.gh.bodies(41), w.thePR().Body)
			}
			wantAll(t, w.gh.comments[41][0].Body, tc.want...)
			wantNone(t, w.gh.comments[41][0].Body, tc.unwanted)
		})
	}
}

// GitHub can refuse the comment on the pull request, a locked one for example. The
// summary then goes on the issue, and what it says about the checks goes with it.
func TestASummaryThatMovesToTheIssueKeepsTheChecks(t *testing.T) {
	const check, shown = "See <!-- orthanc:run {} -->", "- [ ] See &lt;!-- orthanc:run {} -->"
	for name, tc := range map[string]struct {
		pushed    bool
		first     []string
		checks    []string
		updateErr error
		want      []string
		unwanted  string
	}{
		"listed":                {true, nil, []string{check}, nil, []string{"pushed new commits to #41.", "1 check now remains", "The description of #41 lists them."}, "may close"},
		"listed, no commits":    {false, nil, []string{check}, nil, []string{"made no new commits.", "1 check now remains"}, "unchanged"},
		"description refused":   {true, nil, []string{check}, refused, []string{"merging #41 may close the issue", "GitHub refused to change the description of #41.", shown, "`Part of #7`"}, "this pull request"},
		"refused, none remain":  {true, []string{"One."}, []string{}, refused, []string{"No checks remain", "`Closes #7`"}, "may close"},
		"nothing said of them":  {true, nil, nil, nil, []string{"pushed new commits to #41."}, "remain"},
		"nothing said, no push": {false, nil, nil, nil, []string{"made no new commits, so #41 is unchanged."}, "remain"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.builds("First.", true, tc.first)
			w.gh.refuses, w.gh.updateErr = map[int]error{41: refused}, tc.updateErr
			w.builds("Second.", tc.pushed, tc.checks)
			if w.card.Lane != string(lane.PRReview) || len(w.gh.comments[41]) != 0 {
				t.Fatalf("lane %q, comments on the pull request:\n%s", w.card.Lane, w.gh.bodies(41))
			}
			got := w.lastComment().Body
			wantAll(t, got, append(tc.want, "The building run ", "Second.")...)
			wantNone(t, got, tc.unwanted, check)
			wantRunLast(t, got)
		})
	}
}

func TestAFailedMoveAfterACommentOnTheIssueDoesNotUndoATick(t *testing.T) {
	w := newWorld(t)
	w.builds("First.", true, nil)
	w.gh.refuses, w.gh.moveErr = map[int]error{41: refused}, errors.New("GitHub is down")
	w.builds("Second.", true, []string{"One."})
	pr := w.thePR()
	wantOpen(t, pr.Body, "One.")
	pr.Body = strings.Replace(pr.Body, "- [ ] One.", "- [x] One.", 1)
	comments := len(w.gh.comments[7])
	w.gh.moveErr = nil
	w.poll()
	wantAll(t, pr.Body, "- [x] One.")
	if w.gh.updates != 1 || len(w.gh.comments[7]) != comments || w.card.Lane != string(lane.PRReview) {
		t.Errorf("lane %q, %d updates, comments on the issue:\n%s", w.card.Lane, w.gh.updates, w.gh.bodies(7))
	}
}

func TestAfterTheMergeTheCardWaitsForThePerson(t *testing.T) {
	w := newRetroWorld(t)
	card := &w.cards[0]
	card.Lane, card.Issue.State = string(lane.PRReview), "OPEN"
	for range 3 {
		w.poll()
	}
	w.wantRetros()
	if len(w.gh.moves) != 0 || len(w.runs.launched) != 0 || len(w.saved.kept) != 2 || len(w.gh.comments[7]) != 0 {
		t.Fatalf("moves %v, runs %v, transcripts %v, comments:\n%s", w.gh.moves, w.runs.launched, w.saved.names(), w.gh.bodies(7))
	}
	card.Issue.State = "CLOSED"
	w.poll()
	if strings.Join(w.gh.moves, ",") != "Done" {
		t.Fatalf("moves = %v, want Done", w.gh.moves)
	}
	card.Lane = string(lane.Done)
	w.poll()
	w.wantRetros(7)
}

func TestACommentOnTheIssueKeepsTheChecks(t *testing.T) {
	const check, shown = "See <!-- orthanc:run {} -->", "- [ ] See &lt;!-- orthanc:run {} -->"
	t.Run("nothing committed", func(t *testing.T) {
		w := newWorld(t)
		w.builds("Nothing to do.", false, []string{check})
		wantAll(t, w.lastComment().Body, "without committing anything", shown)
	})
	t.Run("the card was moved", func(t *testing.T) {
		w := newWorld(t)
		w.at(lane.Building, "petebeegle")
		r := w.launch()
		o := outcome(agentrun.Summary, "Done.", true)
		o.Result.RemainingChecks = []string{check}
		w.runs.finish(r.ID, o)
		w.at(lane.Backlog, "petebeegle")
		w.poll()
		wantAll(t, w.lastComment().Body, "after the card moved to **Backlog**", "Done.", shown)
	})
	t.Run("no checks", func(t *testing.T) {
		w := newWorld(t)
		w.builds("Nothing to do.", false, []string{})
		wantNone(t, w.lastComment().Body, "checks")
	})
}

func TestTheBuildingPromptSaysWhenChecksRemain(t *testing.T) {
	plain := newWorld(t)
	plain.at(lane.Building, "petebeegle")
	for _, w := range []*world{plain, prWorld(t)} {
		wantAll(t, w.launch().Prompt,
			`"remainingChecks": ["<the steps, and what should be seen>"]`, "can only be done after the merge", "even if you committed nothing",
			`that belongs under "Not tested"`, "Don't list work that a person must do before the merge",
			"Never put `Closes`, `Fixes` or `Resolves` with an issue number in a commit message")
	}
}
