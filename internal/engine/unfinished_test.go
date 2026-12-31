package engine_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

const branch7 = "orthanc/7-add-the-thing"

// holdAtLimit ends run id at the Claude usage limit, with o reported.
func (f *fakeRuns) holdAtLimit(id string, o agentrun.Outcome) {
	o.UsageLimit = true
	f.finish(id, &o)
	if o.Error != "" {
		f.states[id].Phase = runner.Failed
	}
}

// building is a world whose card has a build going.
func building(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.at(lane.Building, "petebeegle")
	w.poll()
	return w
}

func TestOnlyBuildingKeepsUnfinishedWork(t *testing.T) {
	for _, l := range []lane.Lane{lane.Refining, lane.Planning, lane.Building} {
		w := newWorld(t)
		w.at(l, "petebeegle")
		w.poll()
		if got := w.runs.launched[0].SaveUnfinished; got != (l == lane.Building) {
			t.Errorf("%s: SaveUnfinished = %v", l, got)
		}
	}
}

func TestAHeldBuildSaysWhatWasSaved(t *testing.T) {
	const (
		link    = "https://github.com/petebeegle-lab/orthanc/tree/" + branch7
		saved   = "last commit there holds the changes it hadn't committed"
		some    = "last commit there holds some of the changes it hadn't committed, and may not build. The rest could not be saved."
		dropped = "Uncommitted changes were dropped"
		refused = "commits were not pushed"
		nothing = "committed nothing new, so nothing was pushed"
	)
	all := []string{link, saved, some, dropped, refused, nothing}
	for name, tc := range map[string]struct {
		o    agentrun.Outcome
		want []string
	}{
		"all of it":                {agentrun.Outcome{Pushed: true, Saved: true}, []string{link, saved}},
		"some of it":               {agentrun.Outcome{Pushed: true, Saved: true, Uncommitted: true}, []string{link, some}},
		"the commits alone":        {agentrun.Outcome{Pushed: true, Uncommitted: true, SaveError: "too big"}, []string{link, dropped + ": too big."}},
		"nothing, the push failed": {agentrun.Outcome{Error: "a secret", Uncommitted: true}, []string{refused + ": a secret.", dropped}},
		"nothing to save":          {agentrun.Outcome{}, []string{nothing}},
	} {
		t.Run(name, func(t *testing.T) {
			w := building(t)
			w.runs.holdAtLimit("run1", tc.o)
			w.poll()
			w.poll()

			cs := w.gh.others(7)
			if len(cs) != 1 {
				t.Fatalf("comments = %d, want 1 besides the launch:\n%s", len(cs), w.gh.bodies(7))
			}
			body := cs[0].Body
			for _, s := range append([]string{"usage limit", "will retry at"}, tc.want...) {
				if !strings.Contains(body, s) {
					t.Errorf("comment lacks %q:\n%s", s, body)
				}
			}
			for _, s := range all {
				if !slices.ContainsFunc(tc.want, func(w string) bool { return strings.Contains(w, s) }) && strings.Contains(body, s) {
					t.Errorf("comment wrongly says %q:\n%s", s, body)
				}
			}
			if len(w.runs.holds) != 1 || w.card.Lane != string(lane.Building) || len(w.gh.created) != 0 {
				t.Errorf("holds %v, lane %q, opened %d pull requests: want one hold and nothing else", w.runs.holds, w.card.Lane, len(w.gh.created))
			}
		})
	}
}

func TestAHeldPlanningRunSaysNothingOfCommits(t *testing.T) {
	w := newWorld(t)
	w.at(lane.Planning, "petebeegle")
	w.poll()
	w.runs.holdAtLimit("run1", agentrun.Outcome{})
	w.poll()
	if body := w.gh.others(7)[0].Body; strings.Contains(body, "commit") || strings.Contains(body, "pushed") {
		t.Errorf("a planning comment mentions commits:\n%s", body)
	}
}

func TestAnOpenPRIsToldOfUnfinishedCommits(t *testing.T) {
	const (
		saved = "The last one holds changes that were not committed"
		some  = "The last one holds some of the changes that were not committed when the run stopped, and may not build."
	)
	ends := map[string]struct {
		end  func(*fakeRuns, string, agentrun.Outcome)
		want string
	}{
		"timed out":   {(*fakeRuns).stopAtLimit, "ran out of time"},
		"usage limit": {(*fakeRuns).holdAtLimit, "hit the Claude usage limit"},
	}
	for name, tc := range ends {
		for _, moved := range []bool{false, true} {
			t.Run(name+map[bool]string{true: ", after the card moved"}[moved], func(t *testing.T) {
				w := newWorld(t)
				w.gh.prs[branch7] = &gh.PR{Number: 41, State: "open"}
				w.at(lane.Building, "petebeegle")
				w.poll()
				tc.end(w.runs, "run1", agentrun.Outcome{Pushed: true, Saved: true})
				if moved {
					w.at(lane.Backlog, "petebeegle")
				}
				w.gh.moveErr = errors.New("GitHub is down") // the steps are repeated
				w.poll()
				w.gh.moveErr = nil
				w.poll()
				w.poll()

				on := w.gh.others(41)
				if len(on) != 1 || !strings.Contains(on[0].Body, tc.want) || !strings.Contains(on[0].Body, "unfinished") || !strings.Contains(on[0].Body, saved) {
					t.Errorf("comments on the pull request:\n%s", w.gh.bodies(41))
				}
				if n := len(w.gh.others(7)); n != 1 || len(w.gh.created) != 0 {
					t.Errorf("%d comments on the issue and %d pull requests opened:\n%s", n, len(w.gh.created), w.gh.bodies(7))
				}
			})
		}
		t.Run(name+", some changes saved", func(t *testing.T) {
			w := newWorld(t)
			w.gh.prs[branch7] = &gh.PR{Number: 41, State: "open"}
			w.at(lane.Building, "petebeegle")
			w.poll()
			tc.end(w.runs, "run1", agentrun.Outcome{Pushed: true, Saved: true, Uncommitted: true})
			w.poll()
			if body := w.gh.bodies(41); !strings.Contains(body, some) || strings.Contains(body, saved) {
				t.Errorf("comment on the pull request:\n%s", body)
			}
		})
		t.Run(name+", nothing pushed", func(t *testing.T) {
			w := newWorld(t)
			w.gh.prs[branch7] = &gh.PR{Number: 41, State: "open"}
			w.at(lane.Building, "petebeegle")
			w.poll()
			tc.end(w.runs, "run1", agentrun.Outcome{Uncommitted: true})
			w.poll()
			if len(w.gh.comments[41]) != 0 {
				t.Errorf("the pull request was told of commits it didn't get:\n%s", w.gh.bodies(41))
			}
		})
		t.Run(name+", without the extra commit", func(t *testing.T) {
			w := newWorld(t)
			w.gh.prs[branch7] = &gh.PR{Number: 41, State: "open"}
			w.at(lane.Building, "petebeegle")
			w.poll()
			tc.end(w.runs, "run1", agentrun.Outcome{Pushed: true})
			w.poll()
			if body := w.gh.bodies(41); !strings.Contains(body, "unfinished") || strings.Contains(body, saved) {
				t.Errorf("comment on the pull request:\n%s", body)
			}
		})
		t.Run(name+", the pull request is closed", func(t *testing.T) {
			w := newWorld(t)
			w.gh.prs[branch7] = &gh.PR{Number: 41, State: "closed"}
			w.at(lane.Building, "petebeegle")
			w.poll()
			tc.end(w.runs, "run1", agentrun.Outcome{Pushed: true})
			w.poll()
			if len(w.gh.comments[41]) != 0 || len(w.gh.created) != 0 {
				t.Errorf("opened %d pull requests; comments on the closed one:\n%s", len(w.gh.created), w.gh.bodies(41))
			}
		})
	}
}

func TestAHeldBuildWhoseCardMovedIsReportedOnlyIfItPushed(t *testing.T) {
	for _, pushed := range []bool{true, false} {
		w := building(t)
		w.runs.holdAtLimit("run1", agentrun.Outcome{Pushed: pushed})
		w.at(lane.Backlog, "petebeegle")
		w.poll()
		w.poll()

		cs := w.gh.others(7)
		if !pushed && len(cs) != 0 {
			t.Errorf("nothing was pushed, but the issue got:\n%s", w.gh.bodies(7))
		}
		if pushed && (len(cs) != 1 || !strings.Contains(cs[0].Body, "usage limit") || !strings.Contains(cs[0].Body, "**Backlog**") ||
			!strings.Contains(cs[0].Body, "/tree/"+branch7) || strings.Contains(cs[0].Body, "will retry")) {
			t.Errorf("comments:\n%s", w.gh.bodies(7))
		}
		if len(w.runs.retired) != 1 || len(w.runs.launched) != 1 || len(w.runs.holds) != 0 || w.card.Lane != string(lane.Backlog) {
			t.Errorf("retired %v, launched %d, holds %v, lane %q", w.runs.retired, len(w.runs.launched), w.runs.holds, w.card.Lane)
		}
	}
}

func TestAHoldThatSavedWorkRelaunchesAndKeepsItsRetry(t *testing.T) {
	w := building(t)
	w.runs.holdAtLimit("run1", agentrun.Outcome{Pushed: true, Saved: true})
	w.poll()
	w.eng.Now = func() time.Time { return time.Now().Add(24 * time.Hour) }
	w.poll()
	if len(w.runs.launched) != 2 {
		t.Fatalf("launched %d runs, want a relaunch", len(w.runs.launched))
	}
	w.runs.fail("run2", "crash")
	w.poll()
	if len(w.runs.launched) != 3 || w.card.Lane != string(lane.Building) {
		t.Errorf("launched %d, lane %q: want the one retry still there", len(w.runs.launched), w.card.Lane)
	}
}

func TestARunThatFindsTheWorkDoneOpensThePR(t *testing.T) {
	done := outcome(agentrun.Summary, "It was all there.", false)
	done.Ahead = true
	t.Run("no pull request yet", func(t *testing.T) {
		w := building(t)
		w.runs.finish("run1", done)
		w.poll()
		if len(w.gh.created) != 1 || w.gh.created[0].Head != branch7 || !strings.Contains(w.gh.created[0].Body, "It was all there.") {
			t.Errorf("created = %+v, want the branch's pull request", w.gh.created)
		}
		if w.card.Lane != string(lane.PRReview) {
			t.Errorf("lane = %q, want PR Review", w.card.Lane)
		}
	})
	t.Run("its pull request was closed", func(t *testing.T) {
		w := building(t)
		w.gh.prs[branch7] = &gh.PR{Number: 41, State: "closed"}
		w.runs.finish("run1", done)
		w.poll()
		if len(w.gh.created) != 0 || w.card.Lane != string(lane.Blocked) {
			t.Errorf("created %d, lane %q: want Blocked and no new pull request", len(w.gh.created), w.card.Lane)
		}
	})
}

func TestTheBuildingPromptExplainsAnUnfinishedCommit(t *testing.T) {
	p := building(t).runs.launched[0].Prompt
	if !strings.Contains(p, "`"+agentrun.UnfinishedSubject+"`") || !strings.Contains(p, "remove stray files in a new commit") {
		t.Errorf("prompt doesn't say what to do with %q", agentrun.UnfinishedSubject)
	}
}

// A locked pull request refuses every comment, so trying again wouldn't help.
func TestAPRThatRefusesTheCommentDoesNotHoldUpTheCard(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		lane lane.Lane
	}{
		"refused":       {&gh.HTTPError{Status: 403}, lane.Blocked},
		"GitHub's down": {&gh.HTTPError{Status: 502}, lane.Building},
	} {
		t.Run(name, func(t *testing.T) {
			w := building(t)
			w.gh.prs[branch7] = &gh.PR{Number: 41, State: "open"}
			w.gh.refuses = map[int]error{41: tc.err}
			w.runs.stopAtLimit("run1", agentrun.Outcome{Pushed: true})
			w.poll()
			if w.card.Lane != string(tc.lane) || len(w.gh.others(7)) != 1 {
				t.Errorf("lane = %q, want %q; the issue got:\n%s", w.card.Lane, tc.lane, w.gh.bodies(7))
			}
		})
	}
}
