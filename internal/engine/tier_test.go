package engine_test

import (
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/repoconfig"
	"github.com/petebeegle-lab/orthanc/internal/runner"
	"github.com/petebeegle-lab/orthanc/internal/tier"
)

const (
	opus   = "claude-opus-5-6"
	sonnet = "claude-sonnet-5-6"
)

// planned has a Planning run post a plan that names a tier.
func (w *world) planned(name, reason string) {
	w.t.Helper()
	w.start(lane.Planning)
	w.runs.finish(w.lastID(), &agentrun.Outcome{Result: &agentrun.Result{Kind: agentrun.Plan, Body: "1. Do it.", Tier: name, TierReason: reason}})
	w.poll()
	if w.card.Lane != string(lane.PlanReview) {
		w.t.Fatalf("the plan left the card in %q; log:\n%s", w.card.Lane, w.log)
	}
}

// planNote is the comment that holds the plan.
func (w *world) planNote() *gh.Comment {
	w.t.Helper()
	for i, c := range w.gh.comments[7] {
		if strings.HasPrefix(c.Body, planTop) {
			return &w.gh.comments[7][i]
		}
	}
	w.t.Fatal("no plan comment")
	return nil
}

// edits changes the plan comment as a person would.
func (w *world) edits(old, replacement string) {
	w.t.Helper()
	c := w.planNote()
	if !strings.Contains(c.Body, old) {
		w.t.Fatalf("the plan comment lacks %q:\n%s", old, c.Body)
	}
	c.Body = strings.Replace(c.Body, old, replacement, 1)
}

// fails ends the current run in a failure, and returns the retry.
func (w *world) fails() runner.Run {
	w.t.Helper()
	n := len(w.runs.launched)
	w.runs.fail(w.lastID(), "pod crashed")
	w.poll()
	if len(w.runs.launched) != n+1 {
		w.t.Fatalf("the failure led to %d runs, want 1; log:\n%s", len(w.runs.launched)-n, w.log)
	}
	return w.runs.launched[n]
}

// held has the current run hit the usage limit, and returns the one that follows
// the hold.
func (w *world) held() runner.Run {
	w.t.Helper()
	n := len(w.runs.launched)
	w.runs.finish(w.lastID(), &agentrun.Outcome{UsageLimit: true})
	w.poll()
	w.eng.Now = func() time.Time { return time.Now().Add(time.Hour) }
	w.poll()
	w.eng.Now = nil
	if len(w.runs.launched) != n+1 {
		w.t.Fatalf("the hold led to %d runs, want 1; log:\n%s", len(w.runs.launched)-n, w.log)
	}
	return w.runs.launched[n]
}

func (w *world) startNote() string {
	notes := w.gh.launchNotes(7)
	return notes[len(notes)-1].Body
}

func wantTier(t *testing.T, r runner.Run, run, plan tier.Tier) {
	t.Helper()
	if r.Tier != run || r.PlanTier != plan {
		t.Errorf("the %s run has tier %q from a plan's %q, want %q from %q", r.Lane, r.Tier, r.PlanTier, run, plan)
	}
	if s := tier.Defaults()[run]; r.Model != s.Model || r.Effort != s.Effort {
		t.Errorf("the run has %s at %s, want %+v", r.Model, r.Effort, s)
	}
}

func TestAPlansTierIsShownAndSetsTheBuildsModel(t *testing.T) {
	w := newWorld(t)
	w.planned("small", "The plan names every file.")
	if body := w.planNote().Body; !strings.HasPrefix(body, "**Plan** from the planning run:\n\n**Build tier:** small. The plan names every file.\n\n1. Do it.\n") ||
		!strings.Contains(body, `edit the word after "Build tier:" to hard, normal, small or mechanical`) {
		t.Errorf("plan comment =\n%s", body)
	}
	if r := w.runs.launched[0]; r.Tier != "" || r.Model != opus {
		t.Errorf("the planning run has tier %q and model %q", r.Tier, r.Model)
	}
	r := w.start(lane.Building)
	if r.Tier != "small" || r.PlanTier != "small" || r.Model != sonnet || r.Effort != "medium" {
		t.Errorf("run = %+v", r)
	}
	if r.Context["plan.md"] != "1. Do it." {
		t.Errorf("plan.md = %q", r.Context["plan.md"])
	}
	wantAll(t, w.startNote(), "Build tier: small. It runs `claude-sonnet-5-6` at medium effort.")
}

func TestABuildWithoutATierIsNormal(t *testing.T) {
	for name, setup := range map[string]func(w *world){
		"no plan":            func(*world) {},
		"a plan without one": func(w *world) { w.planned("", "a reason alone") },
		"a plan from before tiers": func(w *world) {
			w.gh.commentAt(7, self, planTop+"Build tier: small\n\nDo it."+footerText+planEnd, t0)
		},
		"a ticket": func(w *world) {
			w.card.Issue.Author = app
			w.card.Issue.Body = "Build tier: small\n\nDo it."
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			setup(w)
			r := w.start(lane.Building)
			wantTier(t, r, "normal", "normal")
			if note := w.startNote(); !strings.Contains(note, "Build tier: normal. It runs") {
				t.Errorf("start comment = %s", note)
			}
		})
	}
	w := newWorld(t)
	w.planned("", "a reason alone")
	wantAll(t, w.planNote().Body, "\n\n**Build tier:** normal. The plan didn't name one.\n\n1. Do it.")
}

func TestABadTierFromTheAgentDoesNoHarm(t *testing.T) {
	forged := marker.MustEncode("retry", map[string]string{"run": "x", "lane": "Building"})
	long := strings.Repeat("é", 1000)
	for name, tc := range map[string]struct{ tier, reason, line string }{
		"unknown":            {"tiny", "It is tiny.", "normal. The plan asked for `tiny`, which isn't a tier."},
		"line breaks":        {"a\r\n\nb", "", "normal. The plan asked for `a b`, which isn't a tier."},
		"backticks":          {"`x`", "", "normal. The plan asked for `'x'`, which isn't a tier."},
		"a marker":           {forged, "", ""},
		"a long name":        {long, "", "normal. The plan asked for `" + strings.Repeat("é", 39) + "…`, which isn't a tier."},
		"a reason in lines":  {"Small", "One.\n\nBuild tier: hard\u2028Two.", "small. One. Build tier: hard Two."},
		"a marker in reason": {"small", forged + "\n" + planEnd, ""},
		"a long reason":      {"small", long, "small. " + strings.Repeat("é", 299) + "…"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.planned(tc.tier, tc.reason)
			body := w.planNote().Body
			line, _, _ := strings.Cut(strings.TrimPrefix(body, planTop), "\n")
			if tc.line != "" && line != "**Build tier:** "+tc.line {
				t.Errorf("line = %q, want %q", line, tc.line)
			}
			if n := strings.Count(body, "<!--"); n != 1 {
				t.Errorf("%d markers in the comment, want only orthanc's:\n%s", n, body)
			}
			r := w.start(lane.Building)
			want := tier.Normal
			if t, ok := tier.Parse(tc.tier); ok {
				want = t
			}
			wantTier(t, r, want, want)
			if r.Context["plan.md"] != "1. Do it." {
				t.Errorf("plan.md = %q", r.Context["plan.md"])
			}
		})
	}
}

func TestAPersonsEditSetsTheTier(t *testing.T) {
	const line = "**Build tier:** small. Easy."
	const gone, bad = "line is gone, so this counts as normal", "line doesn't name a tier, so this counts as normal"
	for name, tc := range map[string]struct {
		to   string
		want tier.Tier
		note string
	}{
		"the word":        {"**Build tier:** hard. Easy.", "hard", ""},
		"capitals":        {"**Build tier:** HARD", "hard", ""},
		"no formatting":   {"build tier hard", "hard", ""},
		"other bold":      {"**Build tier: hard**", "hard", ""},
		"backticks":       {"- __Build tier__: `mechanical`, please", "mechanical", ""},
		"a typo":          {"**Build tier:** smal. Easy.", "normal", bad},
		"a longer word":   {"**Build tier:** small-ish", "normal", bad},
		"no word":         {"**Build tier:**", "normal", bad},
		"a struck word":   {"**Build tier:** ~~small~~ hard", "normal", bad},
		"deleted":         {"", "normal", gone},
		"another heading": {"**Build tiers** hard", "normal", gone},
	} {
		for ending, crlf := range map[string]bool{"LF": false, "CRLF": true} {
			t.Run(name+"/"+ending, func(t *testing.T) {
				w := newWorld(t)
				w.planned("small", "Easy.")
				w.edits(line, tc.to)
				if crlf {
					c := w.planNote()
					c.Body = strings.ReplaceAll(c.Body, "\n", "\r\n")
				}
				r := w.start(lane.Building)
				if len(w.runs.launched) != 2 {
					t.Errorf("%d runs, want the plan's and the build's", len(w.runs.launched))
				}
				wantTier(t, r, tc.want, tc.want)
				if note := w.startNote(); !strings.Contains(note, tc.note) || tc.note == "" && strings.Contains(note, "counts as") {
					t.Errorf("start comment = %s", note)
				}
				if plan := r.Context["plan.md"]; tc.note != gone && plan != "1. Do it." {
					t.Errorf("plan.md = %q", plan)
				}
			})
		}
	}
}

func TestReplanningIsToldTheCurrentTier(t *testing.T) {
	const told = "The current plan's tier is"
	w := newWorld(t)
	w.planned("small", "Easy.")
	if strings.Contains(w.runs.launched[0].Prompt, told) {
		t.Error("the first plan was told of a current tier")
	}
	w.edits("small. Easy.", "hard. Easy.")
	r := w.start(lane.Planning)
	wantAll(t, r.Prompt, told+" `hard`", "Keep it unless the work has changed")
	if r.Context["plan.md"] != "1. Do it." {
		t.Errorf("plan.md = %q", r.Context["plan.md"])
	}

	w = newWorld(t)
	w.gh.commentAt(7, self, planTop+"Do it."+footerText+planEnd, t0)
	if r := w.start(lane.Planning); strings.Contains(r.Prompt, told) {
		t.Error("a plan from before tiers has a current tier")
	}
}

func TestARetryGoesOneTierUp(t *testing.T) {
	for from, tc := range map[tier.Tier]struct {
		to   tier.Tier
		note string
	}{
		"mechanical": {"small", "Build tier: small, one up from mechanical because an earlier run failed."},
		"small":      {"normal", "Build tier: normal, one up from small"},
		"normal":     {"hard", "Build tier: hard, one up from normal"},
		"hard":       {"hard", "Build tier: hard. An earlier run failed, but there is no higher tier."},
	} {
		t.Run(string(from), func(t *testing.T) {
			w := newWorld(t)
			w.planned(string(from), "")
			wantTier(t, w.start(lane.Building), from, from)
			wantTier(t, w.fails(), tc.to, from)
			wantAll(t, w.startNote(), tc.note)
		})
	}
}

func TestARetryKeepsItsTierAfterACrash(t *testing.T) {
	w := newWorld(t)
	w.planned("small", "")
	w.start(lane.Building)
	w.runs.fail(w.lastID(), "pod crashed")
	w.runs.launchErr = errFault // the old Job is deleted, and the new one isn't there
	w.poll()
	if len(w.runs.states) != 0 {
		t.Fatalf("the failed Job is still there: %+v", w.runs.states)
	}
	w.runs.launchErr = nil
	w.eng = w.engine(2)
	w.poll()
	wantTier(t, w.runs.launched[len(w.runs.launched)-1], "normal", "small")
}

func TestOnlyOrthancsRetryOfABuildRaisesTheTier(t *testing.T) {
	retry := func(l lane.Lane) string {
		return marker.MustEncode("retry", map[string]string{"run": "x", "lane": string(l)})
	}
	for name, say := range map[string]func(w *world, at time.Time){
		"a person's marker":  func(w *world, at time.Time) { w.gh.commentAt(7, "petebeegle", retry(lane.Building), at) },
		"a Planning retry":   func(w *world, at time.Time) { w.gh.commentAt(7, self, retry(lane.Planning), at) },
		"an older retry":     func(w *world, at time.Time) { w.gh.commentAt(7, self, retry(lane.Building), at.Add(-time.Hour)) },
		"one that is quoted": func(w *world, at time.Time) { w.gh.commentAt(7, self, retry(lane.Building)+planEnd, at) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.at(lane.Building, "petebeegle")
			say(w, w.card.LastMove.At.Add(time.Second))
			w.poll()
			wantTier(t, w.runs.launched[0], "normal", "normal")
		})
	}
	w := newWorld(t)
	w.start(lane.Planning)
	if r := w.fails(); r.Tier != "" || r.Model != opus || r.Effort != "medium" {
		t.Errorf("the Planning retry has %q at %q, tier %q", r.Model, r.Effort, r.Tier)
	}
}

func TestAHoldKeepsTheTierAndANewMoveResetsIt(t *testing.T) {
	w := newWorld(t)
	w.planned("small", "")
	w.start(lane.Building)
	wantTier(t, w.held(), "small", "small")
	wantTier(t, w.fails(), "normal", "small")
	wantTier(t, w.held(), "normal", "small")

	w.edits("small.", "mechanical.")
	wantTier(t, w.held(), "small", "mechanical")

	w.at(lane.Blocked, "petebeegle")
	w.poll()
	wantTier(t, w.start(lane.Building), "mechanical", "mechanical")
}

func TestTheReposModelAndEffortEachWinOverTheTier(t *testing.T) {
	for name, tc := range map[string]struct {
		set           repoconfig.LaneSettings
		model, effort string
	}{
		"model":  {repoconfig.LaneSettings{Model: "haiku"}, "haiku", "high"},
		"effort": {repoconfig.LaneSettings{Effort: "low"}, opus, "low"},
	} {
		t.Run(name, func(t *testing.T) {
			w, _, _ := configWorld(t, repoconfig.Loaded{SHA: "s1", Settings: repoconfig.Settings{Lanes: map[lane.Lane]repoconfig.LaneSettings{lane.Building: tc.set}}})
			w.planned("hard", "")
			r := w.start(lane.Building)
			if r.Model != tc.model || r.Effort != tc.effort || r.Tier != "hard" {
				t.Errorf("run = %s at %s, tier %s", r.Model, r.Effort, r.Tier)
			}
			wantAll(t, w.startNote(), "Build tier: hard. It runs `"+tc.model+"` at "+tc.effort+" effort.")
		})
	}
}

func TestThePlanningPromptDescribesTheTiersAndNoModel(t *testing.T) {
	prompt := newWorld(t).start(lane.Planning).Prompt
	wantAll(t, prompt, "- `hard`: risky", "- `normal`: most", "- `small`: a small change", "- `mechanical`: edits that need no judgement",
		"Pick `normal` when unsure", `"tier": "<`, `"tierReason": "<`)
	for _, model := range []string{"opus", "sonnet", "haiku", "claude-"} {
		if strings.Contains(strings.ToLower(prompt), model) {
			t.Errorf("the prompt names %q", model)
		}
	}
}

// builds takes the card through a build that ends well.
func (w *cardWorld) builds() {
	w.t.Helper()
	w.ends(w.start(lane.Building), 10, outcome(agentrun.Summary, "done", true), spent(1, 400))
	w.poll()
}

func TestACardsTotalHasTheTierItsPlanChose(t *testing.T) {
	for name, tc := range map[string]struct {
		live        func(w *cardWorld)
		tier, model string
		raised      tier.Tier
		says        string
	}{
		"a small build retried at normal": {func(w *cardWorld) {
			w.planned("small", "")
			w.ends(w.start(lane.Building), 3, nil, nil)
			w.ends(w.next(), 10, outcome(agentrun.Summary, "done", true), spent(1, 400))
			w.poll()
		}, "small", "mixed", "normal", "Build tier: small. A retry raised a build to normal."},
		"a tier edited between two builds": {func(w *cardWorld) {
			w.planned("small", "")
			w.builds()
			w.edits("small.", "hard.")
			w.builds()
		}, "mixed", "mixed", "", "Build tier: mixed, because it changed between builds."},
		"a new plan with the same tier": {func(w *cardWorld) {
			w.planned("small", "")
			w.builds()
			w.planned("small", "")
			w.builds()
		}, "small", sonnet, "", "Build tier: small.\n"},
		"a build from before tiers": {func(w *cardWorld) {
			w.past("a", lane.Building, opus, ended("summary", 1, true, 1))
			w.builds()
		}, "unknown", opus, "", "Build tier: unknown, because a build didn't record it."},
		"a Job from before tiers": {func(w *cardWorld) {
			id := w.start(lane.Building)
			w.runs.states[id].Tier, w.runs.states[id].PlanTier = "", ""
			w.ends(id, 10, outcome(agentrun.Summary, "done", true), spent(1, 400))
			w.poll()
		}, "unknown", opus, "", "Build tier: unknown"},
		"never built": {func(w *cardWorld) { w.planned("small", "") }, "none", "none", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			w := newCardWorld(t)
			w.fresh = true
			tc.live(w)
			w.merges()
			w.poll()
			if len(w.metrics.cards) != 1 {
				t.Fatalf("%d cards counted, want 1; log:\n%s", len(w.metrics.cards), w.log)
			}
			if c := w.metrics.cards[0]; c.Tier != tc.tier || c.Model != tc.model || c.Raised != tc.raised {
				t.Errorf("card has tier %q on %q, raised to %q, want %q on %q, raised to %q", c.Tier, c.Model, c.Raised, tc.tier, tc.model, tc.raised)
			}
			if got := w.report(); !strings.Contains(got, tc.says) || tc.says == "" && strings.Contains(got, "tier") {
				t.Errorf("report = %s", got)
			}
			if want := "tier=" + tc.tier + " "; !strings.Contains(w.log.String(), want) {
				t.Errorf("the log lacks %q", want)
			}
		})
	}
}

func TestARunsRecordAndMetricsHoldItsTier(t *testing.T) {
	for name, lost := range map[string]bool{"with its start comment": false, "without it": true} {
		t.Run(name, func(t *testing.T) {
			w := newCardWorld(t)
			w.planned("small", "")
			w.start(lane.Building)
			w.runs.fail(w.lastID(), "pod crashed")
			id := w.next()
			if lost {
				w.gh.comments[7] = w.gh.others(7)
			}
			w.ends(id, 10, outcome(agentrun.Summary, "done", true), nil)
			w.poll()
			rs := w.records()
			if r := rs[len(rs)-1]; r.Tier != "normal" || r.PlanTier != "small" || r.Ended == nil {
				t.Errorf("record = %+v", r)
			}
			var got []string
			for _, f := range w.metrics.finished {
				got = append(got, string(f.Lane)+" "+string(f.Tier))
			}
			if s := strings.Join(got, ", "); s != "Planning , Building small, Building normal" {
				t.Errorf("finished = %s", s)
			}
		})
	}
}

// A tier line that can't be read must not turn into a normal that the person seems
// to have chosen: the new plan replaces the comment, so nothing else would tell them.
func TestReplanningIsToldThatTheTierLineCannotBeRead(t *testing.T) {
	const told, lost = "The current plan's tier is", "The current plan's \"Build tier:\" line can't be read"
	for name, edited := range map[string]string{
		"mistyped":   "**Build tier:** hrad. Easy.",
		"no word":    "**Build tier:**",
		"struck out": "**Build tier:** ~~small~~ hard. Easy.",
		"deleted":    "",
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.planned("small", "Easy.")
			w.edits("**Build tier:** small. Easy.", edited)
			r := w.start(lane.Planning)
			wantAll(t, r.Prompt, lost, "Start your reason by saying so")
			wantNone(t, r.Prompt, told)
		})
	}
}

// orthanc wrote normal because the plan named no tier. Nobody chose it.
func TestReplanningIsNotToldOfATierThatNobodyChose(t *testing.T) {
	const told = "The current plan's tier is"
	for name, tier := range map[string]string{"no tier": "", "an unknown tier": "huge"} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.planned(tier, "Easy.")
			wantNone(t, w.start(lane.Planning).Prompt, "The current plan's")

			w = newWorld(t)
			w.planned(tier, "Easy.")
			w.edits("**Build tier:** normal.", "**Build tier:** hard.")
			wantAll(t, w.start(lane.Planning).Prompt, told+" `hard`")
		})
	}
	w := newWorld(t)
	w.planned("normal", "Easy.")
	wantAll(t, w.start(lane.Planning).Prompt, told+" `normal`")
}
