package engine_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
)

// liveTemplate has an epoch start and "now" as its end, URL-encoded like
// logsTemplate.
const liveTemplate = "https://grafana.example.com/explore?panes=%7B%22expr%22:%22%7Bpod=~%5C%22{job}-.*%5C%22%7D%22,%22from%22:%22{from}%22,%22to%22:%22now%22%7D"

func isLaunch(c gh.Comment) bool {
	ok, _ := marker.Decode(c.Body, "launch", new(any))
	return ok
}

// launchNotes are the comments on n that say a run started.
func (f *fakeGitHub) launchNotes(n int) []gh.Comment {
	var out []gh.Comment
	for _, c := range f.comments[n] {
		if isLaunch(c) {
			out = append(out, c)
		}
	}
	return out
}

// others are the comments on n apart from those that say a run started.
func (f *fakeGitHub) others(n int) []gh.Comment {
	var out []gh.Comment
	for _, c := range f.comments[n] {
		if !isLaunch(c) {
			out = append(out, c)
		}
	}
	return out
}

func TestALaunchPostsALinkToItsLiveLogsOnce(t *testing.T) {
	now := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
	for _, l := range []lane.Lane{lane.Refining, lane.Planning, lane.Building} {
		t.Run(string(l), func(t *testing.T) {
			w := newWorld(t)
			w.eng.LiveURL = liveTemplate
			w.eng.LogsURL = logsTemplate
			w.eng.Timeouts = map[lane.Lane]time.Duration{l: 30 * time.Minute}
			w.eng.Now = func() time.Time { return now }
			w.at(l, "petebeegle")

			w.poll()
			w.poll()

			if n := len(w.gh.comments[7]); n != 1 {
				t.Fatalf("%d comments, want 1:\n%s", n, w.gh.bodies(7))
			}
			link := strings.NewReplacer(
				"{job}", "orthanc-7-run1",
				"{from}", fmt.Sprint(now.Add(-time.Minute).UnixMilli()),
			).Replace(liveTemplate)
			about, record := "", ""
			if l == lane.Building {
				about = "Build tier: normal. It runs `claude-opus-5-6` at medium effort.\n\n"
				record = `,"tier":"normal","planTier":"normal"`
			}
			want := "The " + strings.ToLower(string(l)) + " run `run1` started. Its time limit is 30m, so it ends by 2026-12-27T14:30:00Z.\n\n" + about +
				"[Live logs](" + link + ")\n\n" + `<!-- orthanc:launch {"id":"run1","lane":"` + string(l) + `","model":"claude-opus-5-6","branch":"orthanc/7-add-the-thing"` + record + `} -->`
			if got := w.gh.comments[7][0].Body; got != want {
				t.Errorf("comment =\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestWithoutALiveURLTheLaunchCommentNamesTheJob(t *testing.T) {
	w := newWorld(t)
	w.eng.LogsURL = logsTemplate // its range would end at the launch
	w.eng.Namespace = "orthanc"
	w.at(lane.Building, "petebeegle")

	w.poll()

	body := w.gh.bodies(7)
	if !strings.Contains(body, "Logs: Job `orthanc-7-run1` in namespace `orthanc`.") || strings.Contains(body, "https://") {
		t.Errorf("comment = %s", body)
	}
}

func TestALaunchCommentDoesNotStandInForTheEndingOne(t *testing.T) {
	w := newWorld(t)
	w.at(lane.Building, "petebeegle")
	w.poll()
	w.runs.fail("run1", "boom one")
	w.poll()

	if notes := w.gh.launchNotes(7); len(notes) != 2 || !strings.Contains(notes[0].Body, "`run1`") || !strings.Contains(notes[1].Body, "`run2`") {
		t.Errorf("want a launch comment for the run and one for its retry, got %+v", notes)
	}
	if ends := w.gh.others(7); len(ends) != 1 || !strings.Contains(ends[0].Body, "boom one") {
		t.Fatalf("ending comments = %+v, want the first failure", ends)
	}

	w.runs.fail("run2", "boom two")
	w.poll()

	if ends := w.gh.others(7); len(ends) != 2 || !strings.Contains(ends[1].Body, "boom two") {
		t.Errorf("ending comments = %+v, want the second failure too", ends)
	}
	if w.card.Lane != string(lane.Blocked) || len(w.runs.launched) != 2 {
		t.Errorf("lane %q after %d runs, want Blocked after 2", w.card.Lane, len(w.runs.launched))
	}
}

func TestAFailedLaunchCommentDoesNotFailTheLaunch(t *testing.T) {
	w, m := metricsWorld(t)
	w.eng.Limit = 1
	w.gh.faults = &faults{at: 1} // the comment is the first write to GitHub
	b := laneIndex(t, lane.Building)

	w.observe(w.eng, [3]int{7, b, 0}, [3]int{9, b, 1})

	if len(w.runs.launched) != 1 {
		t.Errorf("launched %v with a limit of 1", launchedIssues(w))
	}
	if len(m.queued) != 1 {
		t.Errorf("queued = %+v, want the run's wait recorded", m.queued)
	}
	if log := w.log.String(); !strings.Contains(log, "level=ERROR") || !strings.Contains(log, errFault.Error()) || !strings.Contains(log, "run=run1") {
		t.Errorf("the log doesn't say the comment failed:\n%s", log)
	}
	if strings.Contains(w.log.String(), "action failed") {
		t.Errorf("the launch was reported as failed:\n%s", w.log)
	}
}

func TestARetroGetsNoLaunchComment(t *testing.T) {
	w := newRetroWorld(t)
	w.poll()
	w.wantRetros(7)
	if n := len(w.gh.comments[7]); n != 0 {
		t.Errorf("%d comments, want none:\n%s", n, w.gh.bodies(7))
	}
}

func TestTheNextRunNeverSeesTheLaunchComment(t *testing.T) {
	w := newWorld(t)
	w.eng.LiveURL = liveTemplate
	w.at(lane.Planning, "petebeegle")
	w.poll()
	w.runs.finish("run1", outcome(agentrun.Plan, "1. Do it.", false))
	w.poll()
	w.at(lane.Building, "petebeegle")
	w.poll()

	if len(w.gh.launchNotes(7)) != 2 {
		t.Fatalf("want two launch comments:\n%s", w.gh.bodies(7))
	}
	next := w.runs.launched[1]
	for name, text := range next.Context {
		if strings.Contains(text, "Live logs") || strings.Contains(text, "time limit is") {
			t.Errorf("%s holds the launch comment:\n%s", name, text)
		}
	}
}

func TestTheLaunchCommentGivesTheLimitTheJobHas(t *testing.T) {
	w := newWorld(t)
	w.eng.Timeouts = map[lane.Lane]time.Duration{lane.Building: 3 * time.Hour}
	w.at(lane.Building, "petebeegle")
	w.poll()
	if body := w.gh.bodies(7); !strings.Contains(body, "limit is 50m,") {
		t.Errorf("comment = %s", body)
	}
}
