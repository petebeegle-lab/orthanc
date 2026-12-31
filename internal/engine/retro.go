package engine

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/controller"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/labcontext"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// A retro looks back over a finished card's runs and opens a pull request on
// the lab's context repository. See docs/decisions.md, "A retro writes to the
// lab's context repository". Merging that creates the issues it proposes: see
// proposals.go. Nothing here moves a card. Saved transcripts show
// that a retro is owed, its Job that one is under way, and a marker on the issue
// that it is done.

// retroSkills are the lab's skills a retro can't run without. Its prompt loads
// the first, which calls the second.
var retroSkills = []string{"skills/retro/SKILL.md", "skills/writing-for-agents/SKILL.md"}

// maxPRBody is the longest pull request description GitHub takes. GitHub counts
// characters, so counting bytes stays under it.
const maxPRBody = 65536

// retroMarker records on the issue that its card had its retro, and which run.
type retroMarker struct {
	Run string `json:"run"`
}

// splitRetros parts the retros from the cards' own runs.
func splitRetros(runs []runner.State) (cards, retros []runner.State) {
	for _, st := range runs {
		if st.Lane == lane.Retro {
			retros = append(retros, st)
		} else {
			cards = append(cards, st)
		}
	}
	return cards, retros
}

// tendRetros clears a half-launched retro and ends or holds a finished one of
// this board. It returns the retros that are left. It works from the
// Jobs alone, so it does the same with the retro turned off, and when the card
// has left the board.
func (e *Engine) tendRetros(ctx context.Context, b config.Board, retros []runner.State) []runner.State {
	var left []runner.State
	for _, st := range retros {
		gone := false
		var err error
		switch {
		case st.Phase == runner.Pending:
			// Polls run one at a time, so no launch can be going on now: a crash
			// left this Job suspended.
			if gone, err = isGone(e.Runs.Cancel(ctx, st.ID)); gone {
				e.Log.InfoContext(ctx, "cleared a retro whose launch was cut off", "issue", st.Issue, "run", st.ID)
			}
		case st.Done() && holds(b, st.Repo):
			gone, err = e.endRetro(ctx, &st)
		}
		if err != nil {
			e.Log.ErrorContext(ctx, "handle the retro; will retry next poll", "issue", st.Issue, "run", st.ID, "err", err)
		}
		if !gone {
			left = append(left, st)
		}
	}
	return left
}

// holds reports whether b is the board for repo's issues.
func holds(b config.Board, repo string) bool {
	return slices.ContainsFunc(b.Repos, func(name string) bool { return strings.EqualFold(b.Owner+"/"+name, repo) })
}

// isGone reports whether err, from cancelling or retiring a run, means that the
// run is gone. One that was gone already is no error.
func isGone(err error) (bool, error) {
	if err != nil && !errors.Is(err, runner.ErrNoRun) {
		return false, err
	}
	return true, nil
}

// endRetro handles a finished retro, and reports whether it is retired. The
// pull request comes first, then the comment with the marker, and the retiring
// last, so a crash repeats steps that are safe to repeat. A hold is set on st.
func (e *Engine) endRetro(ctx context.Context, st *runner.State) (bool, error) {
	if st.RetryAt != nil && e.now().Before(*st.RetryAt) {
		return false, nil
	}
	run, err := e.Runs.Get(ctx, st.ID)
	if errors.Is(err, runner.ErrNoRun) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	limited := run.Outcome != nil && run.Outcome.UsageLimit
	switch {
	case st.RetryAt != nil:
		// The hold is over. The card's transcripts are still there, so it queues
		// for its retro again, behind any waiting card. This is decided by the
		// annotation, because the outcome goes when the pod does.
	case limited:
		until := e.retryAt(run.Outcome)
		if err := e.Runs.Hold(ctx, run.ID, until); err != nil {
			return false, err
		}
		st.RetryAt = &until
		e.Log.InfoContext(ctx, "the retro hit the usage limit", "issue", run.Issue, "run", run.ID, "until", until.Format(time.RFC3339))
		return false, nil
	default:
		said, err := e.reportRetro(ctx, &run)
		if err != nil {
			return false, err
		}
		if err := e.postOnce(ctx, run.Repo, run.Issue, "run", run.ID, said+"\n\n"+e.logsLink(&run),
			marker.MustEncode("retro", retroMarker{Run: run.ID})); err != nil {
			return false, fmt.Errorf("comment on the issue: %w", err)
		}
	}
	gone, err := isGone(e.Runs.Retire(ctx, run.ID))
	if gone {
		e.recordFinished(&run, false)
	}
	return gone, err
}

// reportRetro opens the pull request of a retro that has findings, and returns
// what to say on the issue. That is fixed text: the issue can be public, and
// what the agent wrote, or an error that quotes it, is about a private
// repository. For the same reason neither goes in the log.
func (e *Engine) reportRetro(ctx context.Context, run *runner.State) (string, error) {
	failed := func(what, said string) (string, error) {
		e.Log.WarnContext(ctx, what+"; any commits it pushed are on its branch", "issue", run.Issue, "run", run.ID,
			"repo", run.PushRepo, "branch", run.Branch, "pushed", run.Outcome != nil && run.Outcome.Pushed)
		return said + " It isn't retried.", nil
	}
	switch {
	case run.TimedOut:
		return failed("the retro timed out", "The retro timed out after "+e.timeLimit(run)+".")
	case isFailure(run) || run.Outcome.Result.Kind == agentrun.Question:
		return failed("the retro failed", "The retro failed.")
	case !run.Outcome.Pushed && len(run.Outcome.Result.Proposals) > 0:
		// Without a pull request there is nothing for a person to approve.
		n, them := len(run.Outcome.Result.Proposals), "proposals, which were"
		if n == 1 {
			them = "proposal, which was"
		}
		return fmt.Sprintf("The retro committed nothing, so there is no pull request. It made %d %s not created: see its logs.", n, them), nil
	case !run.Outcome.Pushed:
		return "The retro found nothing to record.", nil
	}
	pr, err := e.retroPR(ctx, run)
	if err != nil {
		return "", fmt.Errorf("open the retro's pull request on %s: %w", run.PushRepo, statusOnly(err))
	}
	return "Retro: " + pr.URL, nil
}

// retroPR returns the pull request from the retro's branch, opening it if there
// is none. One that is closed or merged already is not replaced.
func (e *Engine) retroPR(ctx context.Context, run *runner.State) (gh.PR, error) {
	pr, err := e.GitHub.FindPR(ctx, run.PushRepo, run.Branch)
	if err != nil {
		return gh.PR{}, err
	}
	if pr != nil {
		return *pr, nil
	}
	base, err := e.GitHub.DefaultBranch(ctx, run.PushRepo)
	if err != nil {
		return gh.PR{}, err
	}
	end := prefixed("\n\n", proposalSections(run.Repo, run.Outcome.Result.Proposals))
	end += fmt.Sprintf("\n\nA retro on the runs of %s#%d.\n\n%s\n\n%s", run.Repo, run.Issue, e.logsLink(run), marker.MustEncode("run", runMarker{ID: run.ID}))
	// Only the findings are ever cut: a proposal is published word for word.
	findings := cutToFit(escapeMarkers(strings.TrimSpace(run.Outcome.Result.Body)), maxPRBody-len(end))
	return e.GitHub.CreatePR(ctx, run.PushRepo, gh.NewPR{
		Title: fmt.Sprintf("docs: retro on %s#%d", repoName(run.Repo), run.Issue),
		Head:  run.Branch, Base: base, Body: findings + end,
	})
}

// statusOnly reduces an error from GitHub to its status code. GitHub's message
// can repeat what it was sent, which here is the findings.
func statusOnly(err error) error {
	var he *gh.HTTPError
	if errors.As(err, &he) {
		return fmt.Errorf("HTTP %d", he.Status)
	}
	return errors.New("no usable answer from GitHub")
}

// startRetro starts the retro of the card that has been in Done longest, of
// those that are owed one. The caller has checked that a slot is free. busy
// holds the issues that have a run of their own.
func (e *Engine) startRetro(ctx context.Context, views []controller.View, saver *saver, busy map[string]runner.State) {
	if saver == nil || !saver.listed || e.RetroRepo == "" {
		return
	}
	saved := map[string][]runner.Transcript{}
	for _, t := range saver.saved {
		k := key(t.Repo, t.Issue)
		saved[k] = append(saved[k], t)
	}
	var cards []gh.Card
	for _, v := range views {
		k := key(v.Card.Issue.Repo, v.Card.Issue.Number)
		if _, running := busy[k]; !running && v.Card.Lane == string(lane.Done) && len(saved[k]) > 0 {
			cards = append(cards, v.Card)
		}
	}
	slices.SortStableFunc(cards, func(a, b gh.Card) int {
		return cmp.Or(movedAt(a).Compare(movedAt(b)), cmp.Compare(a.Issue.Number, b.Issue.Number))
	})
	for _, c := range cards {
		if !e.retroReady(ctx, c.Issue.Repo) {
			continue
		}
		trs := saved[key(c.Issue.Repo, c.Issue.Number)]
		r, err := e.prepareRetro(ctx, saver.board, c, trs)
		if err != nil {
			// One bad card must not keep the others from their retros.
			e.Log.ErrorContext(ctx, "prepare the retro; will retry next poll", "issue", c.Issue.Number, "err", err)
			continue
		}
		if r == nil {
			continue
		}
		started, err := e.Runs.Launch(ctx, *r)
		if err != nil {
			// Stop here: there may be a Job, which the next poll clears.
			e.Log.ErrorContext(ctx, "launch the retro; will retry next poll", "issue", c.Issue.Number, "err", err)
			return
		}
		e.Log.InfoContext(ctx, "launched", "issue", c.Issue.Number, "lane", lane.Retro, "run", started.ID, "repo", r.PushRepo, "branch", r.Branch)
		return
	}
}

func movedAt(c gh.Card) time.Time {
	if c.LastMove == nil {
		return time.Time{}
	}
	return c.LastMove.At
}

// retroReady reports whether the lab files for repo were read and hold the
// skills a retro needs. A missing one is logged once per commit.
func (e *Engine) retroReady(ctx context.Context, repo string) bool {
	ls := labOf(ctx, repo)
	if ls.err != nil {
		return false // logged when it was read
	}
	var missing []string
	for _, path := range retroSkills {
		if !slices.ContainsFunc(ls.loaded.Files, func(f labcontext.File) bool { return f.Skill && f.Path == path }) {
			missing = append(missing, path)
		}
	}
	if len(missing) > 0 && e.firstTime(strings.ToLower(repo), "retro-skills", cmp.Or(ls.loaded.SHA, "none")) {
		e.Log.ErrorContext(ctx, "no retro starts: the lab context has no such skill", "repo", repo, "sha", ls.loaded.SHA, "files", missing)
	}
	return len(missing) == 0
}

// prepareRetro returns the retro run a Done card is owed, or nil when it is owed
// none now. The transcripts of a card that never will be are deleted, but not on
// one lookup's word that nothing merged: see goneAfter. board keys the count.
func (e *Engine) prepareRetro(ctx context.Context, board string, c gh.Card, trs []runner.Transcript) (*runner.Run, error) {
	var used []string
	for _, t := range trs {
		used = append(used, t.Branch)
	}
	prs, err := e.cardPRs(ctx, c, used)
	if err != nil {
		return nil, err // no answer, so it neither counts nor ends a count
	}
	merged, open := mergedOf(prs)
	if len(merged) == 0 && !open {
		return nil, e.countUnmerged(ctx, board, c, trs, len(prs))
	}
	delete(e.unmerged[board], key(c.Issue.Repo, c.Issue.Number))
	if len(merged) == 0 {
		return nil, nil // it can still merge, however long that takes
	}
	comments, err := e.GitHub.Comments(ctx, c.Issue.Repo, c.Issue.Number)
	if err != nil {
		return nil, err
	}
	if e.hadRetro(comments) {
		return nil, e.deleteTranscripts(ctx, c, trs, "it had its retro")
	}
	return e.retroRun(ctx, c, trs, merged, comments)
}

// countUnmerged counts a lookup that found the card found pull requests, none of
// them merged or open. The one that makes goneAfter in a row deletes the card's
// transcripts. If that fails the count stays, so the next lookup tries again.
func (e *Engine) countUnmerged(ctx context.Context, board string, c gh.Card, trs []runner.Transcript, found int) error {
	if e.unmerged == nil {
		e.unmerged = map[string]map[string]int{}
	}
	if e.unmerged[board] == nil {
		e.unmerged[board] = map[string]int{}
	}
	counts, card := e.unmerged[board], key(c.Issue.Repo, c.Issue.Number)
	counts[card]++
	if counts[card] == 1 {
		e.Log.InfoContext(ctx, "a card in Done has no merged or open pull request; its transcripts are deleted if that stays so",
			"board", board, "issue", c.Issue.Number, "found", found, "lookups", goneAfter)
	}
	if counts[card] < goneAfter {
		return nil
	}
	if err := e.deleteTranscripts(ctx, c, trs, "no pull request was merged"); err != nil {
		return err
	}
	delete(counts, card)
	return nil
}

// cardPRs returns the card's pull requests, newest first. The branch name comes from the issue's title, so a renamed issue has
// several: used holds those its runs had, and can repeat them or hold empty ones.
func (e *Engine) cardPRs(ctx context.Context, c gh.Card, used []string) ([]gh.PR, error) {
	branches := []string{BranchName(c.Issue.Number, c.Issue.Title)}
	for _, b := range used {
		if b != "" && !slices.Contains(branches, b) {
			branches = append(branches, b)
		}
	}
	var all []gh.PR
	for _, branch := range branches {
		prs, err := e.GitHub.FindPRs(ctx, c.Issue.Repo, branch)
		if err != nil {
			return nil, err
		}
		all = append(all, prs...)
	}
	slices.SortFunc(all, func(a, b gh.PR) int { return cmp.Compare(b.Number, a.Number) })
	return all, nil
}

// mergedOf returns the merged ones of prs, and whether one of prs is open.
func mergedOf(prs []gh.PR) (merged []gh.PR, open bool) {
	for _, pr := range prs {
		if pr.Merged {
			merged = append(merged, pr)
		}
		open = open || pr.State == "open"
	}
	return merged, open
}

// hadRetro reports whether orthanc ended a retro on the issue. Its marker is the
// comment's last: a plan can quote one.
func (e *Engine) hadRetro(comments []gh.Comment) bool {
	return slices.ContainsFunc(comments, func(c gh.Comment) bool {
		return e.decodeLast(c, "retro", new(retroMarker))
	})
}

func (e *Engine) deleteTranscripts(ctx context.Context, c gh.Card, trs []runner.Transcript, why string) error {
	for _, t := range trs {
		if err := e.Transcripts.Delete(ctx, t); err != nil {
			return fmt.Errorf("delete the transcript %s: %w", t.Name, err)
		}
	}
	e.Log.InfoContext(ctx, "deleted a card's transcripts", "issue", c.Issue.Number, "count", len(trs), "reason", why)
	return nil
}

type retroPrompt struct {
	Repo, RepoName, Page, ResultFile string
	Number                           int
	HasPlan                          bool
	Transcripts                      []retroTranscript
}

type retroTranscript struct{ Path, Lane, Started string }

// retroRun builds the retro's run. It uses none of the card repo's settings: it
// works in another repository, so they aren't about it.
func (e *Engine) retroRun(ctx context.Context, c gh.Card, trs []runner.Transcript, merged []gh.PR, comments []gh.Comment) (*runner.Run, error) {
	repo, n := c.Issue.Repo, c.Issue.Number
	base, err := e.GitHub.DefaultBranch(ctx, e.RetroRepo)
	if err != nil {
		return nil, err
	}
	files := map[string]string{"issue.md": e.issueContext(c.Issue, comments)}
	plan, hasPlan, err := e.planFor(ctx, c.Issue, comments)
	if err != nil {
		return nil, err
	}
	if hasPlan {
		files["plan.md"] = plan.text
	}
	pr := merged[0]
	text, err := e.prContext(ctx, repo, &pr)
	if err != nil {
		return nil, err
	}
	for i, other := range merged[1:] {
		if i == 0 {
			text += "\n## The card's other merged pull requests\n\n"
		}
		text += fmt.Sprintf("- #%d: %s\n", other.Number, other.URL)
	}
	files["pr.md"] = text

	trs = slices.Clone(trs)
	slices.SortStableFunc(trs, func(a, b runner.Transcript) int { return a.Started.Compare(b.Started) })
	data := retroPrompt{
		Repo: repo, RepoName: repoName(repo), Number: n, ResultFile: agentrun.ResultFile, HasPlan: hasPlan,
		Page: fmt.Sprintf("%s/retros/%s-%d.md", repoName(repo), e.now().UTC().Format(time.DateOnly), n),
	}
	for _, t := range trs {
		started := "at an unknown time"
		if !t.Started.IsZero() {
			started = t.Started.UTC().Format(time.RFC3339)
		}
		data.Transcripts = append(data.Transcripts, retroTranscript{Path: t.Path(), Lane: string(t.Lane), Started: started})
	}
	var prompt bytes.Buffer
	if err := prompts.ExecuteTemplate(&prompt, "retro.md", data); err != nil {
		return nil, err
	}
	// The clone is the context repo, so only the skills are given as files.
	loaded := labOf(ctx, repo).loaded
	var lab []runner.LabFile
	for _, f := range loaded.Files {
		if f.Skill {
			lab = append(lab, runner.LabFile{Path: f.Path, Data: f.Data, Exec: f.Exec, Skill: true})
		}
	}
	others, err := e.GitHub.OpenIssues(ctx, repo)
	if err != nil {
		return nil, err
	}
	// Checked here and not left to Launch, whose failure stops every retro.
	room := contextRoom(prompt.String(), files, lab)
	if room < 0 {
		return nil, fmt.Errorf("its context is %d bytes over the %d-byte limit", -room, runner.MaxContext)
	}
	files["issues.md"] = e.issuesContext(others, n, room/2)
	room -= len(files["issues.md"])
	if files["pr.diff"], err = e.prDiff(ctx, repo, &pr, "The rest is not available to this run.", room); err != nil {
		return nil, err
	}
	return &runner.Run{
		Repo: repo, Issue: n, Lane: lane.Retro, Model: DefaultModels[lane.Retro], Effort: DefaultEfforts[lane.Retro],
		Deadline: e.deadline(lane.Retro), NoExpiry: true,
		PushRepo: e.RetroRepo, WriteDir: repoName(repo),
		Base: base, Branch: retroBranch(repoName(repo), strconv.Itoa(n)), Push: true,
		LabSHA: loaded.SHA, Lab: lab,
		Prompt: prompt.String(), Context: files, Transcripts: trs,
	}, nil
}
