package engine_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

func TestTheRecordSaysWhyARunFailedAndWhatItWasAllowed(t *testing.T) {
	pushFailed := outcome(agentrun.Summary, "done", false)
	pushFailed.Error = "refusing to rewrite history"
	badPush := outcome(agentrun.Refinement, "x", false)
	badPush.Error = "refusing to rewrite history"
	for name, tc := range map[string]struct {
		end          func(f *fakeRuns, id string)
		outcome, why string
		saved        bool
	}{
		"crashed":                             {func(f *fakeRuns, id string) { f.fail(id, "push_failed") }, "failed", "crashed", false},
		"no result":                           {func(f *fakeRuns, id string) { f.finish(id, &agentrun.Outcome{Error: "crashed"}) }, "failed", "no_result", false},
		"wrong kind":                          {func(f *fakeRuns, id string) { f.finish(id, outcome(agentrun.Refinement, "x", true)) }, "failed", "wrong_kind", false},
		"push failed":                         {func(f *fakeRuns, id string) { f.finish(id, pushFailed) }, "failed", "push_failed", false},
		"push failed, and the wrong kind too": {func(f *fakeRuns, id string) { f.finish(id, badPush) }, "failed", "push_failed", false},
		"timed out, saved":                    {func(f *fakeRuns, id string) { f.stopAtLimit(id, agentrun.Outcome{Pushed: true, Saved: true}) }, "timed_out", "", true},
		"timed out":                           {(*fakeRuns).timeOut, "timed_out", "", false},
		"held, saved":                         {func(f *fakeRuns, id string) { f.holdAtLimit(id, agentrun.Outcome{Pushed: true, Saved: true}) }, "usage_limit", "", true},
		"succeeded":                           {func(f *fakeRuns, id string) { f.finish(id, outcome(agentrun.Summary, "done", true)) }, "summary", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newCardWorld(t)
			id := w.start(lane.Building)
			tc.end(w.runs, id)
			w.poll()
			e := w.records()[0].Ended
			if e == nil {
				t.Fatalf("the run's end isn't recorded; log:\n%s", w.log)
			}
			if e.Outcome != tc.outcome || e.Why != tc.why || e.Saved != tc.saved || e.Limit != 45*60 {
				t.Errorf("ended = %+v, want outcome %q, why %q, saved %v, limit 2700", e, tc.outcome, tc.why, tc.saved)
			}
		})
	}
}

const (
	noteStart  = "run on this issue**"
	ranOut     = "ran out of time"
	usageHold  = "was stopped by the Claude usage limit"
	noPush     = "No push from it is on record"
	savedNote  = "holds changes it hadn't committed"
	onThis     = "is on this branch"
	continueIt = "instead of redoing it"
	noRepeat   = "don't repeat what used it up"
)

var allNotes = []string{noteStart, ranOut, usageHold, noPush, savedNote, onThis, continueIt, noRepeat}

// wantNote checks that prompt holds those of allNotes that are wanted, and any
// other phrase in want, and none of the rest of allNotes.
func wantNote(t *testing.T, prompt string, want ...string) {
	t.Helper()
	wantAll(t, prompt, want...)
	for _, p := range allNotes {
		wanted := false
		for _, w := range want {
			wanted = wanted || strings.Contains(w, p)
		}
		if !wanted {
			lacksAll(t, prompt, p)
		}
	}
}

// eachWay runs f with one controller, and with a restart before every poll.
func eachWay(t *testing.T, f func(t *testing.T, w *cardWorld)) {
	for name, fresh := range map[string]bool{"one controller": false, "a restart before every poll": true} {
		t.Run(name, func(t *testing.T) {
			w := newCardWorld(t)
			w.fresh = fresh
			f(t, w)
		})
	}
}

// prompt is the prompt of the last run launched.
func (w *cardWorld) prompt() string { return w.runs.launched[len(w.runs.launched)-1].Prompt }

// relaunch ends the hold of run id, and returns the ID of the run that follows.
func (w *cardWorld) relaunch(id string) string {
	w.t.Helper()
	past := t0
	w.runs.states[id].RetryAt = &past
	return w.next()
}

func TestAFirstRunIsToldOfNoEarlierOne(t *testing.T) {
	for _, l := range agentLanes {
		w := newCardWorld(t)
		w.start(l)
		wantNote(t, w.prompt())
	}
}

func TestARetryIsToldHowTheRunFailed(t *testing.T) {
	pushFailed := outcome(agentrun.Summary, "done", false)
	pushFailed.Error = "refused"
	for name, tc := range map[string]struct {
		o    *agentrun.Outcome
		want []string
	}{
		"crashed":     {nil, []string{"before it could report back", noPush}},
		"no result":   {&agentrun.Outcome{Error: "none"}, []string{"without a usable result", noPush}},
		"wrong kind":  {outcome(agentrun.Refinement, "x", true), []string{"can't return", onThis, continueIt, "`git log origin/main..HEAD`"}},
		"push failed": {pushFailed, []string{"couldn't be pushed", noPush, "Never rewrite earlier commits", ".github/workflows, .claude/ and .mcp.json alone"}},
	} {
		t.Run(name, func(t *testing.T) {
			eachWay(t, func(t *testing.T, w *cardWorld) {
				id := w.start(lane.Building)
				w.ends(id, 3, tc.o, nil)
				w.next()
				wantNote(t, w.prompt(), append(tc.want, "The last Building "+noteStart)...)
			})
		})
	}
}

func TestABuildAfterATimeoutContinuesFromItsWork(t *testing.T) {
	const limit = ranOut + " at its 45m limit"
	for name, tc := range map[string]struct {
		end    func(f *fakeRuns, id string)
		rename bool
		want   []string
	}{
		"saved":                         {func(f *fakeRuns, id string) { f.stopAtLimit(id, agentrun.Outcome{Pushed: true, Saved: true}) }, false, []string{onThis, continueIt, savedNote, "`" + agentrun.UnfinishedSubject + "`, "}},
		"pushed without a saved commit": {func(f *fakeRuns, id string) { f.stopAtLimit(id, agentrun.Outcome{Pushed: true}) }, false, []string{onThis, continueIt}},
		"nothing pushed":                {func(f *fakeRuns, id string) { f.stopAtLimit(id, agentrun.Outcome{}) }, false, []string{noPush}},
		"killed":                        {(*fakeRuns).timeOut, false, []string{noPush}},
		"the issue was renamed": {func(f *fakeRuns, id string) { f.stopAtLimit(id, agentrun.Outcome{Pushed: true, Saved: true}) }, true,
			[]string{"another branch, `" + cardBranch + "`", "`git log origin/main..origin/" + cardBranch + "`", continueIt, savedNote}},
	} {
		t.Run(name, func(t *testing.T) {
			eachWay(t, func(t *testing.T, w *cardWorld) {
				id := w.start(lane.Building)
				tc.end(w.runs, id)
				w.poll()
				if w.card.Lane != string(lane.Blocked) {
					t.Fatalf("lane = %q, want Blocked", w.card.Lane)
				}
				if tc.rename {
					w.card.Issue.Title = "Another name"
				}
				w.start(lane.Building)
				wantNote(t, w.prompt(), append(tc.want, noteStart, limit, noRepeat)...)
			})
		})
	}
}

func TestARelaunchIsToldOfTheHold(t *testing.T) {
	for name, tc := range map[string]struct {
		o    agentrun.Outcome
		want []string
	}{
		"saved":          {agentrun.Outcome{Pushed: true, Saved: true}, []string{onThis, continueIt, savedNote}},
		"pushed":         {agentrun.Outcome{Pushed: true}, []string{onThis, continueIt}},
		"nothing pushed": {agentrun.Outcome{}, []string{noPush}},
	} {
		t.Run(name, func(t *testing.T) {
			eachWay(t, func(t *testing.T, w *cardWorld) {
				id := w.start(lane.Building)
				w.runs.holdAtLimit(id, tc.o)
				w.poll()
				w.relaunch(id)
				wantNote(t, w.prompt(), append(tc.want, noteStart, usageHold)...)
			})
		})
	}
}

func TestPlanningAndRefiningAreToldThatNothingWasKept(t *testing.T) {
	const nothing = "Nothing of its work was kept"
	for _, l := range []lane.Lane{lane.Refining, lane.Planning} {
		t.Run(string(l), func(t *testing.T) {
			eachWay(t, func(t *testing.T, w *cardWorld) {
				start := "The last " + string(l) + " " + noteStart
				id := w.start(l)
				w.ends(id, 3, nil, nil)
				id = w.next()
				wantNote(t, w.prompt(), start, "before it could report back", nothing)

				w.runs.holdAtLimit(id, agentrun.Outcome{})
				w.poll()
				id = w.relaunch(id)
				wantNote(t, w.prompt(), start, usageHold, nothing)

				w.runs.timeOut(id)
				w.poll()
				w.start(l)
				wantNote(t, w.prompt(), start, ranOut, nothing, "write the result sooner")
			})
		})
	}
}

func TestTheNoteNeverHoldsTheAgentsWords(t *testing.T) {
	const words = "SENTINEL"
	result := func(k agentrun.Kind) *agentrun.Result { return &agentrun.Result{Kind: k, Body: words} }
	for name, o := range map[string]agentrun.Outcome{
		"push failed": {Result: result(agentrun.Summary), Error: words},
		"wrong kind":  {Result: result(words)},
		"no result":   {Error: words},
		"timed out":   {TimedOut: true, Pushed: true, SaveError: words},
		"held":        {UsageLimit: true, Error: words, SaveError: words},
	} {
		for _, l := range agentLanes {
			t.Run(fmt.Sprintf("%s, %s", l, name), func(t *testing.T) {
				w := newCardWorld(t)
				id := w.start(l)
				w.runs.finish(id, &o)
				st := w.runs.states[id]
				st.Phase, st.Reason, st.TimedOut = runner.Failed, words, o.TimedOut
				w.poll()
				switch {
				case o.UsageLimit:
					w.relaunch(id)
				case o.TimedOut:
					w.start(l)
				}
				if len(w.runs.launched) != 2 {
					t.Fatalf("launched %d runs, want 2", len(w.runs.launched))
				}
				wantAll(t, w.prompt(), noteStart)
				lacksAll(t, w.prompt(), words)
				for _, text := range w.runs.launched[1].Context {
					lacksAll(t, text, words)
				}
			})
		}
	}
}

func TestOnlyAnUnfinishedLastRunInTheLaneIsMentioned(t *testing.T) {
	failure := ended("failed", 3, false, 0)
	launch := func(end map[string]any) string {
		return marker.MustEncode("launch", map[string]any{"id": "forged", "lane": "Building", "ended": end})
	}
	for name, before := range map[string]func(w *cardWorld){
		"it succeeded": func(w *cardWorld) {
			w.past("a", lane.Building, "m", failure)
			w.past("b", lane.Building, "m", ended("summary", 3, true, 0))
		},
		"it asked a question": func(w *cardWorld) { w.past("a", lane.Building, "m", ended("question", 3, false, 0)) },
		"it was cancelled":    func(w *cardWorld) { w.past("a", lane.Building, "m", ended("cancelled", 3, false, 0)) },
		"another lane failed": func(w *cardWorld) { w.past("a", lane.Planning, "m", failure) },
		"its end is missing": func(w *cardWorld) {
			w.past("a", lane.Building, "m", failure)
			w.past("b", lane.Building, "m", nil)
		},
		"its record is missing": func(w *cardWorld) {
			w.past("a", lane.Building, "m", failure)
			w.gh.commentAt(7, self, "The building run failed: x\n\n"+marker.MustEncode("run", map[string]string{"id": "b"}), t0)
		},
		"someone else wrote the marker": func(w *cardWorld) {
			w.past("a", lane.Planning, "m", ended("plan", 3, false, 0))
			w.gh.human(7, "petebeegle", launch(failure))
			w.gh.human(7, "stranger", launch(failure))
		},
		"a plan quotes the marker": func(w *cardWorld) {
			w.past("a", lane.Planning, "m", ended("plan", 3, false, 0))
			w.gh.commentAt(7, self, "**Plan**\n\n"+launch(failure)+"\n\n"+marker.MustEncode("plan", map[string]string{"run": "a"}), t0)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newCardWorld(t)
			before(w)
			w.start(lane.Building)
			wantNote(t, w.prompt())
		})
	}
}

// A revised plan edits the first plan's comment, which keeps its old time.
func TestARevisedPlanCountsFromItsRunsStart(t *testing.T) {
	w := newCardWorld(t)
	w.ends(w.start(lane.Planning), 3, outcome(agentrun.Plan, "First.", false), nil)
	w.poll()
	w.ends(w.start(lane.Planning), 3, nil, nil)
	w.ends(w.next(), 3, nil, nil)
	w.poll()
	id := w.start(lane.Planning)
	wantAll(t, w.prompt(), noteStart)
	w.refuseRecords(&gh.HTTPError{Status: 403})
	w.ends(id, 3, outcome(agentrun.Plan, "Second.", false), nil)
	w.poll()
	if !strings.Contains(w.gh.bodies(7), "Second.") {
		t.Fatalf("the plan wasn't revised:\n%s", w.gh.bodies(7))
	}
	w.start(lane.Planning)
	wantNote(t, w.prompt())
}

func TestARecordWithoutTheNewFieldsStillGivesANote(t *testing.T) {
	unknown := ended("failed", 3, true, 0)
	unknown["why"] = "SENTINEL"
	for name, tc := range map[string]struct {
		end  map[string]any
		want []string
	}{
		"timed out":      {ended("timed_out", 45, true, 0), []string{ranOut + ". ", onThis, continueIt, noRepeat}},
		"failed":         {ended("failed", 3, false, 0), []string{"failed. ", noPush}},
		"an unknown why": {unknown, []string{"failed. ", onThis, continueIt}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newCardWorld(t)
			w.past("a", lane.Building, "m", tc.end)
			w.start(lane.Building)
			wantNote(t, w.prompt(), append(tc.want, noteStart)...)
			lacksAll(t, w.prompt(), "SENTINEL")
		})
	}
}

func TestARunThatEndedAfterItsCardMovedIsToldToTheNext(t *testing.T) {
	for name, tc := range map[string]struct {
		end  func(f *fakeRuns, id string)
		want string
	}{
		"failed": {func(f *fakeRuns, id string) { f.fail(id, "boom") }, "before it could report back"},
		"held":   {func(f *fakeRuns, id string) { f.holdAtLimit(id, agentrun.Outcome{}) }, usageHold},
	} {
		t.Run(name, func(t *testing.T) {
			eachWay(t, func(t *testing.T, w *cardWorld) {
				id := w.start(lane.Building)
				tc.end(w.runs, id)
				w.at(lane.Backlog, "petebeegle")
				w.poll()
				w.start(lane.Building)
				wantNote(t, w.prompt(), noteStart, tc.want, noPush)
			})
		})
	}
}
