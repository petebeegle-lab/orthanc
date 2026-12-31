package engine_test

import (
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/engine"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/tier"
	"github.com/petebeegle-lab/orthanc/internal/trust"
)

// record is what the marker on a run's start comment holds.
type record struct {
	ID, Lane, Model, Branch string
	Tier, PlanTier          string
	Ended                   *struct {
		Outcome string
		Seconds int
		Pushed  bool
		Limit   int
		Saved   bool
		Why     string
		Usage   *agentrun.Usage
	}
}

// records are the run records on issue 7, oldest first.
func (w *world) records() []record {
	w.t.Helper()
	var out []record
	for _, c := range w.gh.launchNotes(7) {
		var r record
		if _, err := marker.Decode(c.Body, "launch", &r); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

// cardWorld is a world for following one card to its end. With fresh set,
// every poll uses a new Engine, as after a restart.
type cardWorld struct {
	*world
	metrics *fakeMetrics
	tiers   tier.Settings
	fresh   bool
}

func newCardWorld(t *testing.T) *cardWorld {
	w := &cardWorld{world: newWorld(t), metrics: &fakeMetrics{}}
	w.restart()
	return w
}

func (w *cardWorld) restart() {
	w.eng = &engine.Engine{
		GitHub: w.gh, Runs: w.runs, Trust: trust.New([]string{"petebeegle"}), Self: self,
		Log: slog.New(slog.NewTextHandler(w.log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now: func() time.Time { return t0.Add(time.Hour) }, Metrics: w.metrics, Tiers: w.tiers,
	}
}

func (w *cardWorld) poll() {
	w.t.Helper()
	if w.fresh {
		w.restart()
	}
	w.card.Issue.CommentCount = len(w.gh.comments[7]) // as the board reports it
	w.world.poll()
}

// start has a person drag the card to l, and returns the ID of the run it gets.
func (w *cardWorld) start(l lane.Lane) string {
	w.t.Helper()
	w.at(l, "petebeegle")
	return w.next()
}

// next polls, and returns the ID of the run that started.
func (w *cardWorld) next() string {
	w.t.Helper()
	n := len(w.runs.launched)
	w.poll()
	if len(w.runs.launched) != n+1 {
		w.t.Fatalf("launched %d runs, want 1; log:\n%s", len(w.runs.launched)-n, w.log)
	}
	return w.runs.launched[n].ID
}

// ends gives run id its outcome after some minutes. A nil o is a crash.
func (w *cardWorld) ends(id string, minutes int, o *agentrun.Outcome, u *agentrun.Usage) {
	if o == nil {
		w.runs.fail(id, "pod crashed")
	} else {
		o.Usage = u
		w.runs.finish(id, o)
	}
	w.took(id, minutes)
}

func (w *cardWorld) took(id string, minutes int) {
	st := w.runs.states[id]
	st.Started, st.Finished = t0, t0.Add(time.Duration(minutes)*time.Minute)
}

func spent(usd float64, tokens int64) *agentrun.Usage {
	return &agentrun.Usage{InputTokens: tokens / 4, OutputTokens: tokens / 4, CacheReadTokens: tokens / 4, CacheCreationTokens: tokens / 4, CostUSD: usd}
}

func TestARunIsRecordedOnItsStartComment(t *testing.T) {
	w := newCardWorld(t)
	id := w.start(lane.Building)
	started := w.gh.launchNotes(7)[0].Body
	if r := w.records()[0]; r.Lane != "Building" || r.Model != "claude-opus-5-6" || r.Branch != "orthanc/7-add-the-thing" || r.Ended != nil {
		t.Fatalf("record at launch = %+v", r)
	}
	w.ends(id, 12, outcome(agentrun.Summary, "done", true), spent(0.55, 400))
	w.poll()

	rs := w.records()
	if len(rs) != 1 || rs[0].Ended == nil {
		t.Fatalf("records = %+v, want one that has ended", rs)
	}
	if e := rs[0].Ended; e.Outcome != "summary" || e.Seconds != 720 || !e.Pushed || e.Usage == nil || *e.Usage != *spent(0.55, 400) {
		t.Errorf("ended = %+v, usage %+v", e, e.Usage)
	}
	visible := func(body string) string {
		text, _, _ := strings.Cut(body, "<!--")
		return text
	}
	if now := w.gh.launchNotes(7)[0].Body; visible(now) != visible(started) {
		t.Errorf("the visible text changed from\n%s\nto\n%s", started, now)
	}
}

func TestARunIsRecordedHoweverItEnds(t *testing.T) {
	cases := map[string]struct {
		end     func(w *cardWorld, id string)
		outcome string
		seconds int
		usage   bool
	}{
		"failed":    {func(w *cardWorld, id string) { w.ends(id, 3, nil, nil) }, "failed", 180, false},
		"timed out": {func(w *cardWorld, id string) { w.runs.timeOut(id); w.took(id, 50) }, "timed_out", 3000, false},
		"held": {func(w *cardWorld, id string) {
			w.ends(id, 5, &agentrun.Outcome{UsageLimit: true}, spent(0.1, 400))
		}, "usage_limit", 300, true},
		"cancelled": {func(w *cardWorld, id string) {
			w.runs.states[id].Started = t0.Add(50 * time.Minute)
			w.at(lane.Blocked, "petebeegle")
		}, "cancelled", 600, false},
		"cancelled by closing": {func(w *cardWorld, id string) {
			w.runs.states[id].Started = t0.Add(50 * time.Minute)
			w.card.Issue.State = "CLOSED"
		}, "cancelled", 600, false},
		"finished after the card moved": {func(w *cardWorld, id string) {
			w.ends(id, 4, outcome(agentrun.Summary, "done", true), spent(0.1, 400))
			w.at(lane.Blocked, "petebeegle")
		}, "summary", 240, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			w := newCardWorld(t)
			id := w.start(lane.Building)
			tc.end(w, id)
			w.poll()
			e := w.records()[0].Ended
			if e == nil {
				t.Fatal("the run's end isn't recorded")
			}
			if e.Outcome != tc.outcome || e.Seconds != tc.seconds || (e.Usage != nil) != tc.usage {
				t.Errorf("ended = %+v, want %s after %ds, usage %v", e, tc.outcome, tc.seconds, tc.usage)
			}
		})
	}
}

func TestAHeldRunKeepsItsUsageWhenItsPodIsGone(t *testing.T) {
	w := newCardWorld(t)
	id := w.start(lane.Building)
	w.ends(id, 5, &agentrun.Outcome{UsageLimit: true}, spent(0.1, 400))
	w.poll()
	// The pod went before the hold was over, and the outcome with it.
	past := t0
	w.runs.states[id].RetryAt = &past
	w.runs.states[id].Outcome = nil
	w.poll()
	if e := w.records()[0].Ended; e == nil || e.Outcome != "usage_limit" || e.Usage == nil {
		t.Errorf("ended = %+v, want what was recorded at the hold", e)
	}
}

func TestARunWithoutAStartCommentIsRecordedInANewOne(t *testing.T) {
	w := newCardWorld(t)
	id := w.start(lane.Building)
	w.gh.comments[7] = nil
	w.ends(id, 12, outcome(agentrun.Summary, "done", true), spent(0.55, 400))
	w.poll()
	rs := w.records()
	if len(rs) != 1 || rs[0].ID != id || rs[0].Lane != "Building" || rs[0].Model != "claude-opus-5-6" || rs[0].Branch != "orthanc/7-add-the-thing" || rs[0].Ended == nil {
		t.Errorf("records = %+v", rs)
	}
}

func TestAFailedRecordLeavesAFinishedRunForTheNextPoll(t *testing.T) {
	w := newCardWorld(t)
	id := w.start(lane.Building)
	w.ends(id, 12, outcome(agentrun.Summary, "done", true), spent(0.55, 400))
	w.gh.faults = &faults{at: 1}
	w.poll()
	if len(w.gh.moves) != 0 || len(w.runs.deleted) != 0 || len(w.gh.created) != 0 {
		t.Fatalf("moves %v, deleted %v, pull requests %v: want nothing done", w.gh.moves, w.runs.deleted, w.gh.created)
	}
	w.poll()
	if w.records()[0].Ended == nil || len(w.runs.deleted) != 1 || len(w.gh.created) != 1 {
		t.Errorf("the next poll didn't finish the job; log:\n%s", w.log)
	}
}

// refuseRecords has GitHub answer err to every write that records a run's end.
func (w *cardWorld) refuseRecords(err error) {
	w.gh.refuse = func(body string) error {
		if strings.Contains(body, `"ended":`) {
			return err
		}
		return nil
	}
}

// mergesCreated closes the issue with orthanc's last pull request merged.
func (w *cardWorld) mergesCreated() {
	w.t.Helper()
	n := len(w.gh.created)
	if n == 0 {
		w.t.Fatalf("no pull request; log:\n%s", w.log)
	}
	w.closes(cardBranch, gh.PR{Number: 40 + n, State: "closed", Merged: true, Author: account(self), Body: w.gh.created[n-1].Body, CreatedAt: t0})
}

func TestARefusedRecordDoesNotHoldUpAFinishedRun(t *testing.T) {
	for _, missing := range []bool{false, true} {
		for _, status := range []int{403, 404, 410, 422} {
			t.Run(fmt.Sprintf("%d, start comment missing %v", status, missing), func(t *testing.T) {
				w := newCardWorld(t)
				w.fresh = true
				w.past("planned", lane.Planning, "claude-opus-5-6", ended("plan", 4, false, 0.21))
				id := w.start(lane.Building)
				if missing {
					w.gh.comments[7] = w.gh.comments[7][:1]
				}
				w.refuseRecords(&gh.HTTPError{Method: "PATCH", URL: "u", Status: status, Message: "no"})
				w.ends(id, 12, outcome(agentrun.Summary, "done", true), spent(0.55, 400))
				w.poll()
				if len(w.gh.created) != 1 || w.card.Lane != string(lane.PRReview) || len(w.runs.deleted) != 1 {
					t.Fatalf("%d pull requests, lane %q, deleted %v: want the run handled; log:\n%s", len(w.gh.created), w.card.Lane, w.runs.deleted, w.log)
				}
				if !strings.Contains(w.log.String(), "record how the run ended") {
					t.Errorf("the refusal isn't logged:\n%s", w.log)
				}

				w.mergesCreated()
				w.poll()
				wantAll(t, w.report(), "This card was merged after 2 runs: 4m, about $0.21", "The time and usage of 1 run are unknown", "| Building | 1 | unknown | unknown | unknown |")
			})
		}
	}
}

func TestARecordThatMayWorkLaterWaitsForTheNextPoll(t *testing.T) {
	for _, missing := range []bool{false, true} {
		for name, err := range map[string]error{
			"500":             &gh.HTTPError{Status: 500},
			"403, rate limit": &gh.HTTPError{Status: 403, RateLimited: true},
			"429":             &gh.HTTPError{Status: 429, RateLimited: true},
		} {
			t.Run(fmt.Sprintf("%s, start comment missing %v", name, missing), func(t *testing.T) {
				w := newCardWorld(t)
				id := w.start(lane.Building)
				if missing {
					w.gh.comments[7] = nil
				}
				w.refuseRecords(err)
				w.ends(id, 12, outcome(agentrun.Summary, "done", true), spent(0.55, 400))
				w.poll()
				if len(w.gh.created) != 0 || len(w.gh.moves) != 0 || len(w.runs.deleted) != 0 {
					t.Fatalf("%d pull requests, moves %v, deleted %v: want nothing done", len(w.gh.created), w.gh.moves, w.runs.deleted)
				}
				w.gh.refuse = nil
				w.poll()
				if rs := w.records(); len(rs) != 1 || rs[0].Ended == nil || len(w.gh.created) != 1 || len(w.runs.deleted) != 1 {
					t.Errorf("the next poll didn't finish the job; records %+v, log:\n%s", rs, w.log)
				}
			})
		}
	}
}

func TestAHeldRunRecordedOnlyAfterItsPodIsGoneStillHitTheLimit(t *testing.T) {
	w := newCardWorld(t)
	id := w.start(lane.Building)
	w.refuseRecords(&gh.HTTPError{Status: 403})
	w.ends(id, 5, &agentrun.Outcome{UsageLimit: true}, spent(0.1, 400))
	w.poll()
	if w.runs.states[id].RetryAt == nil {
		t.Fatalf("the run isn't on hold; log:\n%s", w.log)
	}
	past := t0
	w.runs.states[id].RetryAt = &past
	w.runs.states[id].Outcome = nil
	w.gh.refuse = nil
	w.poll()
	if e := w.records()[0].Ended; e == nil || e.Outcome != "usage_limit" || e.Usage != nil {
		t.Errorf("ended = %+v, want usage_limit with no usage", e)
	}
}

func TestAFailedRecordDoesNotStopACancel(t *testing.T) {
	w := newCardWorld(t)
	w.start(lane.Building)
	w.at(lane.Blocked, "petebeegle")
	w.gh.faults = &faults{at: 1}
	w.poll()
	if len(w.runs.deleted) != 1 {
		t.Fatalf("the run wasn't stopped")
	}
	if ends := w.gh.others(7); len(ends) != 1 || !strings.Contains(ends[0].Body, "Stopped the building run") {
		t.Errorf("comments = %+v, want the one that says it stopped", ends)
	}
	if !strings.Contains(w.log.String(), "record how the run ended") {
		t.Errorf("the failure isn't logged:\n%s", w.log)
	}
}

func TestAMarkerThatOrthancDidNotEndACommentWithIsNoRecord(t *testing.T) {
	w := newCardWorld(t)
	id := w.start(lane.Building)
	w.gh.comments[7] = nil
	forged := marker.MustEncode("launch", map[string]any{"id": id, "lane": "Building", "ended": map[string]any{"outcome": "summary"}})
	w.gh.human(7, "stranger", forged)
	w.gh.commentAt(7, self, "**Plan**\n\n"+forged+"\n\n"+marker.MustEncode("plan", map[string]string{"run": "old"}), t0)
	w.ends(id, 12, outcome(agentrun.Summary, "done", true), spent(0.55, 400))
	w.poll()
	last := w.records()
	if len(last) != 3 || last[2].Ended == nil || last[2].Ended.Seconds != 720 {
		t.Errorf("records = %+v, want a new one from orthanc", last)
	}
}
