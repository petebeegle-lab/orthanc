package engine

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/template"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/controller"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/labcontext"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/metrics"
	"github.com/petebeegle-lab/orthanc/internal/repoconfig"
	"github.com/petebeegle-lab/orthanc/internal/runner"
	"github.com/petebeegle-lab/orthanc/internal/tier"
	"github.com/petebeegle-lab/orthanc/internal/trust"
)

// DefaultModels are the Claude models for the retro and the agent lanes, apart from
// Building, whose model comes from its tier (docs/decisions.md, "The plan picks the
// build's tier").
var DefaultModels = map[lane.Lane]string{
	lane.Refining: "claude-opus-5-6",
	lane.Planning: "claude-opus-5-6",
	lane.Retro:    "claude-opus-5-6",
}

// DefaultEfforts are the Claude Code effort levels for the same lanes.
var DefaultEfforts = map[lane.Lane]string{
	lane.Refining: "medium",
	lane.Planning: "medium",
	lane.Retro:    "medium",
}

//go:embed prompts/*.md
var promptFiles embed.FS

var prompts = template.Must(template.ParseFS(promptFiles, "prompts/*.md"))

// GitHub is what the engine reads and writes on GitHub.
type GitHub interface {
	MoveCard(ctx context.Context, projectID, itemID, fieldID, optionID string) error
	Comments(ctx context.Context, repo string, number int) ([]gh.Comment, error)
	CreateComment(ctx context.Context, repo string, number int, body string) (int64, error)
	UpdateComment(ctx context.Context, repo string, id int64, body string) error
	DefaultBranch(ctx context.Context, repo string) (string, error)
	FindPR(ctx context.Context, repo, head string) (*gh.PR, error)
	FindPRs(ctx context.Context, repo, head string) ([]gh.PR, error)
	Reviews(ctx context.Context, repo string, number int) ([]gh.Review, error)
	ReviewComments(ctx context.Context, repo string, number int) ([]gh.ReviewComment, error)
	PRDiff(ctx context.Context, repo string, number, limit int) (gh.Diff, error)
	ClosedPRs(ctx context.Context, repo string, since time.Time) ([]gh.PR, error)
	ReadPR(ctx context.Context, repo string, number int) (gh.PR, error)
	CreatePR(ctx context.Context, repo string, p gh.NewPR) (gh.PR, error)
	UpdatePR(ctx context.Context, repo string, number int, body string) error
	OpenIssues(ctx context.Context, repo string) ([]gh.Issue, error)
	OpenMilestones(ctx context.Context, repo string) ([]gh.Milestone, error)
	Issue(ctx context.Context, repo string, number int) (gh.Issue, error)
	ParentIssue(ctx context.Context, repo string, number int) (gh.Parent, error)
	CreateSubIssue(ctx context.Context, p gh.Parent, title, body string) (id string, number int, err error)
	ParentOf(ctx context.Context, repo string, number int) (int, error)
	CreateIssue(ctx context.Context, repo, title, body string) (id string, number int, err error)
	NewestIssue(ctx context.Context, repo string) (int, error)
	IssuesAfter(ctx context.Context, repo string, number int) ([]gh.NewIssue, error)
	AddCard(ctx context.Context, projectID, issueID string) (itemID, lane string, err error)
	BlockedBy(ctx context.Context, repo string, number int) ([]int, error)
	AddBlockedBy(ctx context.Context, repo string, number, blocker int) error
}

// Runs starts and inspects agent runs.
type Runs interface {
	Launch(ctx context.Context, r runner.Run) (runner.Run, error)
	Get(ctx context.Context, id string) (runner.State, error)
	// Cancel deletes the Job of a run that is still going, or never started.
	Cancel(ctx context.Context, id string) error
	// Retire ends a finished run whose result is handled. Its Job stays a while
	// for its logs, but no other call returns the run again.
	Retire(ctx context.Context, id string) error
	All(ctx context.Context) ([]runner.State, error)
	Hold(ctx context.Context, id string, until time.Time) error
}

// Metrics is where the engine reports runs. See docs/decisions.md, "Metrics
// are in-memory counters".
type Metrics interface {
	// RunFinished reports a run that was retired or cancelled, once. The
	// outcome is plan, tickets, refinement, summary, question, no_changes, failed,
	// timed_out, usage_limit or cancelled. The tier is empty if it wasn't a build.
	// usage is nil when Claude reported none.
	RunFinished(l lane.Lane, outcome, model string, t tier.Tier, d time.Duration, usage *agentrun.Usage)
	// Queued reports how long a card waited before its first run in l started.
	Queued(l lane.Lane, wait time.Duration)
	// ActiveRuns reports every run that has not finished, once per poll. A run
	// missing from it has ended since the last report.
	ActiveRuns(runs []metrics.ActiveRun)
	// RepoConfigValid reports whether repo's .github/orthanc.yaml lets runs
	// launch: true when it is valid or absent, false when it is invalid.
	RepoConfigValid(repo string, valid bool)
	// CardFinished reports a closed card, once for each result it closes with.
	CardFinished(c metrics.Card)
	// ExpectCards says that cards built by model, whose plan chose buildTier, may
	// finish, so that their series begin at zero. It is called on every poll.
	ExpectCards(model, buildTier string)
}

// LabContexts reads the lab's context repo for the repo a run is in.
type LabContexts interface {
	Load(ctx context.Context, repo string) (labcontext.Loaded, error)
}

// RepoConfigs reads a repo's settings from the default branch.
type RepoConfigs interface {
	Load(ctx context.Context, repo string) (repoconfig.Loaded, error)
}

// Engine is the controller's Observer that acts on the board.
type Engine struct {
	GitHub  GitHub
	Runs    Runs
	Trust   trust.Allowlist
	Self    string // the App's bot login
	Log     *slog.Logger
	Models  map[lane.Lane]string // defaults to DefaultModels
	Efforts map[lane.Lane]string // defaults to DefaultEfforts
	Tiers   tier.Settings        // what each build tier runs on; nil means tier.Defaults
	Limit   int                  // most runs at once; 0 means DefaultLimit
	Backoff time.Duration        // how long a usage-limited run waits when Claude gave no reset time; 0 means DefaultBackoff
	Now     func() time.Time     // defaults to time.Now
	// Timeouts are each lane's run time limit; a missing lane gets
	// runner.DefaultDeadline, and nothing runs longer than runner.MaxDeadline.
	Timeouts map[lane.Lane]time.Duration
	// CPUs is the CPU limit of the step that runs Claude, for the prompt; 0
	// leaves it out.
	CPUs float64
	// LogsURL is a template for a link to a run's logs; see logsLink.
	LogsURL string
	// LiveURL is a template for a link that follows a run's logs while it works;
	// see liveLink.
	LiveURL string
	// Namespace is where Jobs run; it names the logs when a link has no template.
	Namespace string
	// Metrics receives run telemetry; nil means none.
	Metrics Metrics
	// Repos supplies each repo's .github/orthanc.yaml; nil means every repo
	// runs on the built-in defaults.
	Repos RepoConfigs
	// Lab supplies the lab's shared context for each run; nil means runs get
	// none and the Job is as it was without it.
	Lab LabContexts
	// Transcripts keeps each run's transcript for its card's retro; nil means
	// none are kept.
	Transcripts Transcripts
	// RetroRepo is the repository (owner/name) retros write to, the one Lab
	// reads. No retro starts while it or Transcripts is unset, but one that has a
	// Job is still handled.
	RetroRepo string

	logMu  sync.Mutex
	logged map[string]string // what was last logged per repo and kind, by config SHA

	cardsSeen map[string]bool        // see reportCards
	retros    map[string]*retroWatch // by board; see createProposed
	// missing is the transcripts whose card is missing, by board and transcript
	// name. It only delays a delete; see cleanTranscripts.
	missing map[string]map[string]absence
	// unmerged is how many lookups in a row found no merged and no open pull
	// request for a card in Done, by board and card key. It only delays a delete;
	// see prepareRetro.
	unmerged map[string]map[string]int
}

// DefaultLimit is how many runs may be active at once when Limit is not set.
const DefaultLimit = 2

// DefaultBackoff is how long a usage-limited run waits when Claude gave no
// reset time.
const DefaultBackoff = 30 * time.Minute

// holdSlack is added to Claude's reset time, so the retry doesn't land on the
// second the limit lifts.
const holdSlack = time.Minute

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) limit() int {
	if e.Limit > 0 {
		return e.Limit
	}
	return DefaultLimit
}

// retryAt is when a run held for the usage limit may start again: a minute
// after the reset time Claude gave, if that is still ahead, else the back-off.
func (e *Engine) retryAt(o *agentrun.Outcome) time.Time {
	now := e.now()
	if o != nil && o.ResetsAt != nil && o.ResetsAt.After(now) {
		return o.ResetsAt.Add(holdSlack)
	}
	backoff := e.Backoff
	if backoff <= 0 {
		backoff = DefaultBackoff
	}
	return now.Add(backoff)
}

// candidate is a card whose actions include a Launch, waiting for a slot.
type candidate struct {
	card    gh.Card
	run     *runner.State
	in      Input
	actions []Action
	since   time.Time // when the card entered its lane
}

// Observe handles every card on a freshly polled board. Everything but a
// Launch happens at once. Launches are queued: they start in the order the
// cards entered their lanes, while fewer than the limit of runs are active.
// The count comes from the Jobs and the queue from the board, so neither is
// kept between polls. What an Engine does keep only saves work or delays the
// delete of a transcript, and a restart can lose it. A retro starts last, if a
// slot is left. The issues that merged retros proposed are created after that,
// and need no slot.
func (e *Engine) Observe(ctx context.Context, b config.Board, board gh.Board, views []controller.View) {
	runs, err := e.Runs.All(ctx)
	if err != nil {
		e.Log.ErrorContext(ctx, "list runs", "err", err)
		return
	}
	ctx = context.WithValue(ctx, cfgKey{}, e.loadConfigs(ctx, views))
	ctx = context.WithValue(ctx, labKey{}, e.loadLabs(ctx, views))
	e.expectCards(ctx, views)
	saver := e.newSaver(ctx, b, board)
	now := e.now()
	// Retros are taken out before runs are matched to cards: a retro's card is in
	// Done and closed, which would cancel it.
	runs, retros := splitRetros(runs)
	retros = e.tendRetros(ctx, b, retros)
	latest := map[string]runner.State{}
	for _, st := range runs {
		k := key(st.Repo, st.Issue)
		if cur, ok := latest[k]; !ok || st.Created.After(cur.Created) {
			latest[k] = st
		}
	}
	e.reportActive(slices.Concat(runs, retros))
	active := 0
	var holdUntil time.Time
	for _, st := range slices.Concat(runs, retros) {
		// A Job that has not finished holds a slot, a suspended one included.
		if !st.Done() {
			active++
		}
		if st.RetryAt != nil && st.RetryAt.After(now) && st.RetryAt.After(holdUntil) {
			holdUntil = *st.RetryAt
		}
	}
	var queue []candidate
	// cardOwed is set when a card may still need a run that this poll couldn't
	// start, or a run has just hit the usage limit. No retro goes ahead of it. A
	// launch that GitHub refused doesn't count: it may never start.
	cardOwed := false
	for _, v := range views {
		c := v.Card
		var run *runner.State
		if st, ok := latest[key(c.Issue.Repo, c.Issue.Number)]; ok {
			if st.Done() {
				if st, err = e.Runs.Get(ctx, st.ID); err != nil {
					e.Log.ErrorContext(ctx, "read run", "issue", c.Issue.Number, "run", st.ID, "err", err)
					cardOwed = true
					continue
				}
				// Not left until the run is retired: it can wait to be relaunched for
				// longer than Kubernetes keeps its Job.
				saver.save(ctx, &st)
			}
			run = &st
		}
		var since time.Time
		if c.LastMove != nil {
			since = c.LastMove.At
		}
		in := Input{
			Lane:   lane.Lane(c.Lane),
			Closed: c.Issue.State == "CLOSED",
			Mover:  MoverOf(c.LastMove, e.Self, e.Trust.Allows),
			Run:    run,
			Now:    now,
		}
		// A held run is not a failure, so it needs no retry count, and reading
		// the comments on every poll of a long hold would waste API calls.
		held := run != nil && run.Outcome != nil && run.Outcome.UsageLimit
		if run != nil && !in.Closed && run.Done() && in.Lane == run.Lane && !held && isFailure(run) {
			retried, err := e.retried(ctx, c, run)
			if err != nil {
				e.Log.ErrorContext(ctx, "read comments; will retry next poll", "issue", c.Issue.Number, "err", err)
				cardOwed = true
				continue
			}
			in.Retried = retried
		}
		// A build that pushed nothing may still have a PR from an earlier run.
		if run != nil && !in.Closed && run.Done() && in.Lane == run.Lane && !held && builtNothing(run) {
			pr, err := e.GitHub.FindPR(ctx, c.Issue.Repo, branchOf(c, run))
			if err != nil {
				e.Log.ErrorContext(ctx, "find the PR; will retry next poll", "issue", c.Issue.Number, "err", err)
				cardOwed = true
				continue
			}
			in.OpenPR, in.NeverPR = pr != nil && pr.State == "open", pr == nil
		}
		// The move to Building approves the current plan, which may be a split.
		if run == nil && !in.Closed && in.Lane == lane.Building && (in.Mover == Human || in.Mover == Self) {
			s, err := e.currentSplit(ctx, c.Issue.Repo, c.Issue.Number)
			if err != nil {
				e.Log.ErrorContext(ctx, "look for a split; will retry next poll", "issue", c.Issue.Number, "err", err)
				cardOwed = true
				continue
			}
			in.Split = s.state()
		}
		actions := Decide(in)
		if len(actions) == 0 {
			continue
		}
		if slices.ContainsFunc(actions, func(a Action) bool { return a.Kind == Launch }) {
			queue = append(queue, candidate{card: c, run: run, in: in, actions: actions, since: since})
			continue
		}
		if slices.ContainsFunc(actions, func(a Action) bool { return a.Kind == Hold }) {
			cardOwed = true
		}
		_ = e.act(ctx, board, saver, c, run, in, actions) // act logged the error
	}

	slices.SortStableFunc(queue, func(a, b candidate) int {
		if d := a.since.Compare(b.since); d != 0 {
			return d
		}
		return cmp.Compare(a.card.Issue.Number, b.card.Issue.Number)
	})
	limit := e.limit()
	for i, q := range queue {
		blocked := e.configBlocks(ctx, q.card.Issue.Repo)
		switch {
		case blocked != "":
			e.Log.InfoContext(ctx, "queued", "issue", q.card.Issue.Number, "position", i+1, "reason", blocked)
		case holdUntil.After(now):
			e.Log.InfoContext(ctx, "queued", "issue", q.card.Issue.Number, "position", i+1, "reason", "usage limit hold", "until", holdUntil.Format(time.RFC3339))
		case active >= limit:
			e.Log.InfoContext(ctx, "queued", "issue", q.card.Issue.Number, "position", i+1, "reason", "concurrency limit", "active", active, "limit", limit)
		default:
			err := e.act(ctx, board, saver, q.card, q.run, q.in, q.actions)
			switch {
			case err == nil:
				active++
			case !gh.IsRefused(err):
				cardOwed = true
			}
		}
	}
	// One retro at a time, counting one that is held or not yet handled.
	if len(retros) == 0 && !cardOwed && !holdUntil.After(now) && active < limit {
		e.startRetro(ctx, views, saver, latest)
	}
	e.reportCards(ctx, views, latest)
	e.createProposed(ctx, b, board)
}

// reportActive reports the unfinished runs among runs, for the dashboard.
func (e *Engine) reportActive(runs []runner.State) {
	if e.Metrics == nil {
		return
	}
	var active []metrics.ActiveRun
	for _, st := range runs {
		if st.Done() {
			continue
		}
		a := metrics.ActiveRun{Repo: st.Repo, Issue: st.Issue, Lane: st.Lane, Job: runner.JobName(st.Issue, st.ID), Started: startOf(&st)}
		if st.Deadline > 0 {
			a.Deadline = a.Started.Add(st.Deadline)
		}
		active = append(active, a)
	}
	e.Metrics.ActiveRuns(active)
}

// startOf is when run's Job started, or was created if it hasn't yet.
func startOf(run *runner.State) time.Time {
	if run.Started.IsZero() {
		return run.Created
	}
	return run.Started
}

// act runs one card's actions. It logs the error that stopped them, and returns it.
func (e *Engine) act(ctx context.Context, board gh.Board, saver *saver, c gh.Card, run *runner.State, in Input, actions []Action) error {
	e.Log.InfoContext(ctx, "acting", "issue", c.Issue.Number, "lane", c.Lane, "mover", in.Mover.String(), "actions", fmt.Sprint(actions))
	if err := e.execute(ctx, board, saver, c, run, actions); err != nil {
		e.Log.ErrorContext(ctx, "action failed; will retry next poll", "issue", c.Issue.Number, "err", err)
		return err
	}
	return nil
}

func key(repo string, n int) string { return fmt.Sprintf("%s#%d", strings.ToLower(repo), n) }

func (e *Engine) execute(ctx context.Context, board gh.Board, saver *saver, c gh.Card, run *runner.State, actions []Action) error {
	// Before anything else, so that if it fails the next poll repeats it with the
	// card and the Job as they were. A write that GitHub refuses would hold up the
	// result for good, so that run goes on without its record.
	if run != nil && run.Done() {
		err := e.recordEnd(ctx, run, false)
		switch {
		case gh.IsRefused(err):
			e.Log.ErrorContext(ctx, "GitHub refused to record how the run ended; the card's total will count it as unknown", "issue", run.Issue, "run", run.ID, "err", err)
		case err != nil:
			return fmt.Errorf("record how the run ended: %w", err)
		}
	}
	for _, a := range actions {
		var err error
		switch a.Kind {
		case Move:
			err = e.move(ctx, board, c, a.Lane)
		case Launch:
			err = e.launch(ctx, c, run, a.Lane)
		case CreateTickets:
			err = e.createTickets(ctx, board, c)
			var refused *splitRefusal
			if errors.As(err, &refused) {
				// The actions that follow are for a split that was created.
				return e.stopSplit(ctx, board, c, refused)
			}
		case Hold:
			err = e.Runs.Hold(ctx, run.ID, e.retryAt(run.Outcome))
		case CancelRun, RetireRun:
			saver.save(ctx, run) // the log goes with the Job
			if a.Kind == CancelRun {
				err = e.Runs.Cancel(ctx, run.ID)
			} else {
				err = e.Runs.Retire(ctx, run.ID)
			}
			switch {
			case errors.Is(err, runner.ErrNoRun):
				err = nil // already handled or gone, and counted then
			case err == nil:
				e.recordFinished(run, a.Kind == CancelRun)
			}
			if err == nil && a.Kind == CancelRun {
				// After the stop, so that a GitHub error can't keep the run going.
				if err := e.recordEnd(ctx, run, true); err != nil {
					e.Log.ErrorContext(ctx, "record how the run ended; the card's total will count it as unknown", "issue", run.Issue, "run", run.ID, "err", err)
				}
			}
		case Post:
			err = e.post(ctx, c, run, a.Post)
		}
		if err != nil {
			return fmt.Errorf("%v: %w", a, err)
		}
	}
	return nil
}

func (e *Engine) move(ctx context.Context, board gh.Board, c gh.Card, to lane.Lane) error {
	opt := board.Status.OptionID(string(to))
	if opt == "" {
		return fmt.Errorf("the board has no %q Status option", to)
	}
	return e.GitHub.MoveCard(ctx, board.ID, c.ItemID, board.Status.ID, opt)
}

type promptData struct {
	Repo, Title, Branch, ResultFile string
	Number                          int
	HasPlan, HasLab, HasPR          bool
	HasQuestion, HasRefinement      bool
	HasTickets                      bool
	HasChecks                       bool // the last pull request lists remaining checks
	Base                            string
	RepoName                        string
	Tier                            tier.Tier // for Planning, the current plan's; empty if it has none
	TierLost                        bool      // for Planning, the current plan's tier line can't be read
	Budget                          string    // see budget
	LastRun                         string    // see lastRunNote
}

// budget tells a run how long it has and how many CPUs.
func budget(limit time.Duration, cpus float64) string {
	s := fmt.Sprintf("This run's time limit is %s, counted from its launch: waiting for a node, cloning and setup use it up too. You are stopped %s after the launch, at the time in `$%s` (compare it with `date -u`).",
		formatDuration(limit), formatDuration(runner.StopAfter(limit)), agentrun.EnvStopAt)
	if cpus <= 0 {
		return s
	}
	unit := "CPUs"
	if cpus == 1 {
		unit = "CPU"
	}
	return s + fmt.Sprintf(" You have %s %s, even if `nproc` shows more, so don't run two heavy commands at once.", strconv.FormatFloat(cpus, 'f', -1, 64), unit)
}

func (e *Engine) launch(ctx context.Context, c gh.Card, prior *runner.State, l lane.Lane) error {
	repo, n := c.Issue.Repo, c.Issue.Number
	base, err := e.GitHub.DefaultBranch(ctx, repo)
	if err != nil {
		return err
	}
	comments, err := e.GitHub.Comments(ctx, repo, n)
	if err != nil {
		return err
	}
	files := map[string]string{"issue.md": e.issueContext(c.Issue, comments)}
	// Only a build takes a ticket's description for its plan. The other lanes'
	// prompts say plan.md is an earlier run's.
	var build buildTier
	plan, hasPlan := e.plan(comments)
	if l == lane.Building {
		var approved approvedPlan
		if approved, hasPlan, err = e.planFor(ctx, c.Issue, comments); err != nil {
			return err
		}
		plan = approved.text
		build = e.buildTierOf(c, approved, comments)
	}
	if hasPlan {
		files["plan.md"] = plan
	}
	question, hasQuestion := e.question(comments, l)
	if hasQuestion {
		files["question.md"] = question
	}
	// Nobody has approved a proposal, so a build never gets it: it follows the plan.
	hasRefinement := false
	if l == lane.Refining || l == lane.Planning {
		var text string
		if text, hasRefinement = e.refinement(comments); hasRefinement {
			files["refinement.md"] = text
		}
	}
	var others []gh.Issue
	if l == lane.Refining {
		if others, err = e.GitHub.OpenIssues(ctx, repo); err != nil {
			return err
		}
		milestones, err := e.GitHub.OpenMilestones(ctx, repo)
		if err != nil {
			return err
		}
		files["milestones.md"] = e.milestonesContext(milestones)
	}
	var tickets []existing
	if l == lane.Planning {
		// Without them the run could propose the same work again, so a failed read
		// stops the launch, and the next poll tries again.
		if tickets, err = e.existingTickets(ctx, repo, n, comments); err != nil {
			return fmt.Errorf("read the tickets of earlier splits: %w", err)
		}
	}
	branch := BranchName(n, c.Issue.Title)
	var pr *gh.PR // the open one
	hasChecks := false
	if l == lane.Building {
		last, err := e.GitHub.FindPR(ctx, repo, branch)
		if err != nil {
			return err
		}
		// A merged pull request's list still counts: a check can have failed.
		var checks string
		if checks, last, hasChecks = e.checksContext(last); hasChecks {
			files["remaining-checks.md"] = checks
		}
		if last != nil && last.State == "open" {
			pr = last
		}
	}
	if pr != nil {
		if files["pr.md"], err = e.prContext(ctx, repo, pr); err != nil {
			return err
		}
	}
	var prompt bytes.Buffer
	data := promptData{Repo: repo, RepoName: repoName(repo), Title: c.Issue.Title, Branch: branch, ResultFile: agentrun.ResultFile, Number: n, HasPlan: hasPlan, HasPR: pr != nil, HasQuestion: hasQuestion, HasRefinement: hasRefinement, HasTickets: len(tickets) > 0, HasChecks: hasChecks, Base: base}
	if l == lane.Planning {
		data.Tier, data.TierLost = e.currentTier(comments)
	}
	cfg := configOf(ctx, repo)
	// The Job gets the same value, so the prompt can't promise another.
	limit := cfg.Settings.Deadline(l, e.deadline(l))
	data.Budget = budget(limit, e.CPUs)
	data.LastRun = e.lastRunNote(comments, l, branch, base)
	labLoaded := labOf(ctx, repo).loaded
	var lab []runner.LabFile
	for _, f := range labLoaded.Files {
		lab = append(lab, runner.LabFile{Path: f.Path, Data: f.Data, Exec: f.Exec, Skill: f.Skill})
		if f.Path == "lab/AGENTS.md" {
			data.HasLab = true
		}
	}
	if err := prompts.ExecuteTemplate(&prompt, strings.ToLower(string(l))+".md", data); err != nil {
		return err
	}
	if text := cfg.Prompts[l]; text != "" {
		trimmed := strings.TrimRight(prompt.String(), "\n")
		prompt.Reset()
		prompt.WriteString(trimmed + "\n\n## Repository instructions\n\n" + text)
	}
	// The files that can be cut to fit come last. No run has more than one.
	if l == lane.Refining {
		files["issues.md"] = e.issuesContext(others, n, contextRoom(prompt.String(), files, lab))
	}
	if len(tickets) > 0 {
		files["tickets.md"] = e.ticketsContext(tickets, contextRoom(prompt.String(), files, lab))
	}
	if pr != nil {
		if files["pr.diff"], err = e.prDiff(ctx, repo, pr, "For all of it, run: git diff origin/"+base+"...HEAD", contextRoom(prompt.String(), files, lab)); err != nil {
			return err
		}
	}
	model, effort := e.modelFor(ctx, repo, l, build.run)
	r, err := e.Runs.Launch(ctx, runner.Run{
		Repo: repo, Issue: n, Lane: l, Model: model, Effort: effort, Tier: build.run, PlanTier: build.plan,
		Deadline:    limit,
		ClaudeImage: cfg.Settings.AgentImage, ConfigSHA: cfg.SHA,
		LabSHA: labLoaded.SHA, Lab: lab,
		Base: base, Branch: branch, Push: l == lane.Building, SaveUnfinished: l == lane.Building,
		Prompt: prompt.String(), Context: files,
	})
	if err != nil {
		return err
	}
	e.Log.InfoContext(ctx, "launched", "issue", n, "lane", l, "run", r.ID, "branch", branch)
	// A retry or a relaunch after a hold has a prior run, and would report that
	// run's whole time as waiting.
	if e.Metrics != nil && prior == nil && c.LastMove != nil {
		e.Metrics.Queued(l, e.now().Sub(c.LastMove.At))
	}
	// The run is going, so a comment that fails must not fail the launch: the
	// poll would count a free slot too many. It isn't tried again.
	if err := e.postLaunch(ctx, &r, build.about); err != nil {
		e.Log.ErrorContext(ctx, "comment that the run started; it gets no live link", "issue", n, "run", r.ID, "err", err)
	}
	return nil
}

// postLaunch says on the issue that r has just started, and where to watch it.
// aboutTier is what to say of a build's tier.
func (e *Engine) postLaunch(ctx context.Context, r *runner.Run, aboutTier string) error {
	now := e.now()
	if aboutTier != "" {
		aboutTier += fmt.Sprintf(" It runs `%s` at %s effort.\n\n", r.Model, r.Effort)
	}
	_, err := e.GitHub.CreateComment(ctx, r.Repo, r.Issue, fmt.Sprintf(
		"The %s run `%s` started. Its time limit is %s, so it ends by %s.\n\n%s%s\n\n%s",
		strings.ToLower(string(r.Lane)), r.ID, formatDuration(r.Deadline), now.Add(r.Deadline).UTC().Format(time.RFC3339), aboutTier, e.liveLink(r, now),
		marker.MustEncode("launch", launchMarker{ID: r.ID, Lane: r.Lane, Model: r.Model, Branch: r.Branch, Tier: r.Tier, PlanTier: r.PlanTier})))
	return err
}

// issueContext renders the issue and its trusted comments. Text by anyone off
// the allowlist is left out, unless orthanc created the issue (see wrote). So are
// orthanc's own comments: its plan, its last question and its last proposal have
// files of their own.
func (e *Engine) issueContext(is gh.Issue, comments []gh.Comment) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s (#%d)\n\n", is.Title, is.Number)
	if e.Trust.Allows(is.Author.Login) || e.wrote(is) {
		b.WriteString(strings.TrimSpace(is.Body) + "\n")
	} else {
		b.WriteString("(The issue's description is left out: its author is not on orthanc's allowlist.)\n")
	}
	var shown int
	for _, cm := range comments {
		if !e.trusted(cm.Author) {
			continue
		}
		if shown == 0 {
			b.WriteString("\n## Comments\n")
		}
		shown++
		fmt.Fprintf(&b, "\n### %s, %s\n\n%s\n", cm.Author.Login, cm.CreatedAt.UTC().Format(time.RFC3339), strings.TrimSpace(cm.Body))
	}
	return b.String()
}

type planMarker struct {
	Run string `json:"run"`
	// Split is how many tickets the run proposed in place of a plan, 0 for a plan.
	Split int `json:"split,omitempty"`
	// Tier means that orthanc wrote a tier line below the header. Plans from before
	// tiers have none.
	Tier bool `json:"tier,omitempty"`
	// TierUnnamed means that the plan named no tier, or an unknown one, so orthanc
	// wrote normal there.
	TierUnnamed bool `json:"tierUnnamed,omitempty"`
	// TicketTiers is Tier for a split: orthanc wrote a tier line in each ticket.
	TicketTiers bool `json:"ticketTiers,omitempty"`
}

// planMarkerOpen is how the marker on a plan comment starts.
const planMarkerOpen = "<!-- orthanc:plan "

// endsWithPlan reports whether body's last marker is a plan's, so that any other
// marker in it may be the agent's own text.
func endsWithPlan(body string) bool {
	return strings.HasPrefix(body[max(strings.LastIndex(body, "<!-- orthanc:"), 0):], planMarkerOpen)
}

// planComment returns orthanc's current plan comment and its marker. The marker
// is the comment's last: the plan above it can quote one.
func (e *Engine) planComment(comments []gh.Comment) (gh.Comment, planMarker, bool) {
	for _, c := range slices.Backward(comments) {
		i := strings.LastIndex(c.Body, planMarkerOpen)
		if i < 0 || !e.isSelf(c.Author) {
			continue
		}
		var m planMarker
		if ok, _ := marker.Decode(c.Body[i:], "plan", &m); ok {
			return c, m, true
		}
	}
	return gh.Comment{}, planMarker{}, false
}

// plan returns orthanc's current plan, without what upsertPlan put around it.
// The plan can hold any text, so each part is removed only from where orthanc
// put it. Text that a person's edit makes doubtful is kept: an extra line does
// a run no harm, and a missing one does.
func (e *Engine) plan(comments []gh.Comment) (string, bool) {
	c, m, ok := e.planComment(comments)
	if !ok {
		return "", false
	}
	if m.Split > 0 {
		if reason, tickets, err := readSplit(c.Body, m); err == nil {
			return splitText(reason, tickets), true
		}
		// An edit broke it. The run gets the comment as it is.
		return strings.TrimSpace(c.Body[:strings.LastIndex(c.Body, planMarkerOpen)]), true
	}
	body := planBody(c)
	if m.Tier {
		_, _, body, _ = cutTierLine(body)
	}
	return strings.TrimSpace(body), true
}

// planBody is a plan comment without its marker, footer and header. The tier line,
// if it has one, comes first.
func planBody(c gh.Comment) string {
	i := strings.LastIndex(c.Body, planMarkerOpen)
	_, below, _ := strings.Cut(c.Body[i:], "-->")
	// GitHub's web editor can save a comment with CRLF line endings.
	body := strings.ReplaceAll(c.Body[:i]+below, "\r\n", "\n")
	body = strings.TrimSpace(body)
	body = strings.TrimSpace(planFooterAtEnd.ReplaceAllLiteralString(body, ""))
	body = strings.TrimPrefix(body, planHeader)
	return strings.TrimPrefix(body, legacyPlanHeader)
}

// questionMarker opens a question in orthanc's comment: the lane that asked,
// and the run whose plan was current then, if there was a plan. A plan is
// edited in place, so comment times can't tell whether it is newer than the
// question. A question-end marker closes the question.
type questionMarker struct {
	Lane lane.Lane `json:"lane"`
	Plan string    `json:"plan,omitempty"`
}

// markQuestion wraps the agent's question in its markers. The text is escaped,
// so it can't hold a marker of its own.
func (e *Engine) markQuestion(ctx context.Context, repo string, n int, l lane.Lane, text string) (string, error) {
	comments, err := e.GitHub.Comments(ctx, repo, n)
	if err != nil {
		return "", err
	}
	_, plan, _ := e.planComment(comments)
	return marker.MustEncode("question", questionMarker{Lane: l, Plan: plan.Run}) +
		"\n\n" + escapeMarkers(text) + "\n\n" + marker.MustEncode("question-end", struct{}{}), nil
}

// question renders the question orthanc last posted for a run in l, with the
// time it was asked. There is none once a newer plan has replaced the one that
// was current then, or, for Refining, once a proposal has followed it.
func (e *Engine) question(comments []gh.Comment, l lane.Lane) (string, bool) {
	for _, c := range slices.Backward(comments) {
		if !e.isSelf(c.Author) {
			continue
		}
		if l == lane.Refining && e.isRefinement(c) {
			return "", false
		}
		var m questionMarker
		if ok, _ := marker.Decode(c.Body, "question", &m); !ok || m.Lane != l {
			continue
		}
		if _, plan, _ := e.planComment(comments); m.Plan != plan.Run {
			return "", false
		}
		_, text, _ := strings.Cut(c.Body, "<!-- orthanc:question ")
		_, text, _ = strings.Cut(text, "-->")
		text, _, ok := strings.Cut(text, "<!-- orthanc:question-end ")
		if !ok {
			return "", false // someone edited the comment
		}
		return fmt.Sprintf("Asked by an earlier %s run at %s:\n\n%s\n", l, c.CreatedAt.UTC().Format(time.RFC3339), strings.TrimSpace(text)), true
	}
	return "", false
}

// isSelf reports whether a is orthanc's own App. A reader of anything orthanc
// may have written asks this first: anyone can copy a marker.
func (e *Engine) isSelf(a gh.Account) bool { return isOrthanc(a, e.Self) }

const (
	// planHeader labels the plan without being a heading, so it never stacks
	// on the agent's own. legacyPlanHeader is what older comments start with.
	planHeader       = "**Plan** from the planning run:"
	legacyPlanHeader = "## Plan"

	// planFooter opens the footer below the plan. planFooterAtEnd reads it back
	// from comments already posted, so if this wording or logsLink's changes, it
	// must still match the old one.
	planFooter = "\n---\nTo change it, comment"
)

// planFooterAtEnd matches the footer, with or without a logs link, where it
// ends the text. A plan can hold a --- line or quote the footer; neither is
// followed by the end of the comment.
var planFooterAtEnd = regexp.MustCompile(regexp.QuoteMeta(planFooter) +
	`[^\n]*(\n+(\[Logs\]\(\S*\)|Logs: Job [^\n]*))?$`)

// post writes what kind says about run. An ending that can leave unfinished
// commits is told on the branch's open pull request too.
func (e *Engine) post(ctx context.Context, c gh.Card, run *runner.State, kind PostKind) error {
	if err := e.postResult(ctx, c, run, kind); err != nil {
		return err
	}
	switch kind {
	case PostTimeout, PostHeld, PostLate, PostLateHeld:
		return e.postUnfinished(ctx, c, run)
	}
	return nil
}

func (e *Engine) postResult(ctx context.Context, c gh.Card, run *runner.State, kind PostKind) error {
	repo, n := c.Issue.Repo, c.Issue.Number
	if kind == PostUnreadableSplit { // no run is involved
		return e.postUnreadable(ctx, c)
	}
	body := ""
	if run.Outcome != nil && run.Outcome.Result != nil {
		body = strings.TrimSpace(run.Outcome.Result.Body)
	}
	switch kind {
	case PostPlan:
		if run.Outcome.Result.Kind == agentrun.Tickets {
			return e.upsertPlan(ctx, repo, n, e.splitComment(run, run.Outcome.Result))
		}
		return e.upsertPlan(ctx, repo, n, fmt.Sprintf("%s\n\n%s\n\n%s\n%s and drag the card back to **Planning**. To approve it, drag the card to **Building**. "+
			"To change only the build tier, edit the word after \"Build tier:\" to hard, normal, small or mechanical, then drag the card to **Building**.\n\n%s\n\n%s",
			planHeader, tierLine(run.Outcome.Result.Tier, run.Outcome.Result.TierReason), body, planFooter, e.logsLink(run), marker.MustEncode("plan", planMarker{Run: run.ID, Tier: true, TierUnnamed: !namesTier(run.Outcome.Result)})))
	case PostPR:
		return e.postPR(ctx, c, run, body)
	case PostRefinement:
		return e.postOnce(ctx, repo, n, "run", run.ID, fmt.Sprintf("**Proposed description** from the refining run:\n\n%s\n\n%s\n\n%s",
			markRefinement(run, body), refinementFooter, e.logsLink(run)))
	case PostQuestion:
		body, err := e.markQuestion(ctx, repo, n, run.Lane, body)
		if err != nil {
			return err
		}
		return e.postOnce(ctx, repo, n, "run", run.ID, fmt.Sprintf(
			"**The %s run has a question** and stopped until it's answered:\n\n%s\n\nAnswer in a comment, then drag the card back to **%s**.\n\n%s",
			strings.ToLower(string(run.Lane)), body, run.Lane, e.logsLink(run)))
	case PostNoChanges:
		return e.postOnce(ctx, repo, n, "run", run.ID, fmt.Sprintf(
			"The building run finished without committing anything, so there is no pull request. It said:\n\n%s\n\nDrag the card back to **Building** to try again.\n\n%s", escapeMarkers(body)+prefixed("\n\n", checksNote(c, run)), e.logsLink(run)))
	case PostRetry:
		return e.postOnce(ctx, repo, n, "run", run.ID, fmt.Sprintf(
			"The %s run failed: %s\n\nRetrying once. %s",
			strings.ToLower(string(run.Lane)), e.failureReason(run), e.logsLink(run)),
			marker.MustEncode("retry", retryMarker{Run: run.ID, Lane: run.Lane}))
	case PostFailure:
		return e.postOnce(ctx, repo, n, "run", run.ID, fmt.Sprintf(
			"The %s run failed: %s\n\n%s\n\nDrag the card back to **%s** to try again.",
			strings.ToLower(string(run.Lane)), e.failureReason(run), e.logsLink(run), run.Lane))
	case PostTimeout:
		smaller := "comment with what to leave out and drag it back to **Planning**."
		switch run.Lane {
		case lane.Refining:
			smaller = "comment with what to leave out and drag it back to **Refining**. To have it planned as it is, drag it to **Ready**."
		case lane.Building:
			smaller = "comment with what to leave out and drag it to **Planning** for a smaller plan. To run it again as it is, drag it back to **Building**."
		}
		return e.postOnce(ctx, repo, n, "run", run.ID, fmt.Sprintf(
			"The %s run timed out after %s. It isn't retried, because another run would get the same time limit.%s\n\nThe card is probably too big for one run. Split it into smaller cards, or %s\n\n%s",
			strings.ToLower(string(run.Lane)), e.timeLimit(run), prefixed("\n\n", savedWork(c, run)), smaller, e.logsLink(run)))
	case PostLate:
		what := escapeMarkers(body)
		switch {
		case what == "" || wrongKind(run):
			what = "It failed: " + e.failureReason(run) + prefixed(" ", savedWork(c, run))
		case run.Outcome.Result.Kind == agentrun.Question:
			var err error
			if what, err = e.markQuestion(ctx, repo, n, run.Lane, body); err != nil {
				return err
			}
		case run.Outcome.Result.Kind == agentrun.Refinement:
			what = markRefinement(run, body)
		case run.Outcome.Result.Kind == agentrun.Tickets:
			what = escapeMarkers(splitText(body, number(run.Outcome.Result.Tickets))) +
				"\n\nThis split can't be approved. For one that can, drag the card back to **Planning**."
		default:
			what += prefixed("\n\n", checksNote(c, run))
		}
		return e.postOnce(ctx, repo, n, "run", run.ID, fmt.Sprintf(
			"The %s run finished after the card moved to **%s**, so the card stays where you put it. Its result:\n\n%s\n\n%s",
			strings.ToLower(string(run.Lane)), c.Lane, what, e.logsLink(run)))
	case PostHeld:
		return e.postOnce(ctx, repo, n, "run", run.ID, fmt.Sprintf(
			"Hit the Claude usage limit. The run is on hold and will retry at %s.%s\n\n%s",
			e.retryAt(run.Outcome).UTC().Format(time.RFC3339), prefixed("\n\n", savedWork(c, run)), e.logsLink(run)))
	case PostLateHeld:
		return e.postOnce(ctx, repo, n, "run", run.ID, fmt.Sprintf(
			"The %s run hit the Claude usage limit. The card has since moved to **%s**, so it stays where you put it and the run won't start again.\n\n%s\n\n%s",
			strings.ToLower(string(run.Lane)), c.Lane, savedWork(c, run), e.logsLink(run)))
	case PostCancelled:
		return e.postOnce(ctx, repo, n, "run", run.ID, fmt.Sprintf(
			"Stopped the %s run: the card moved to **%s**.\n\n%s", strings.ToLower(string(run.Lane)), c.Lane, e.logsLink(run)))
	}
	return fmt.Errorf("unknown post kind %d", kind)
}

// failureReason says why run failed, for a comment. The reason can carry text
// the agent wrote, so it cannot open an HTML comment: one there would be read
// as orthanc's own marker. Escaping, unlike removing markers, leaves
// nothing that a nested marker could reassemble into.
func (e *Engine) failureReason(run *runner.State) string {
	return escapeMarkers(e.rawFailureReason(run))
}

func escapeMarkers(s string) string { return strings.ReplaceAll(s, "<!--", "&lt;!--") }

// postUnfinished says on the branch's open pull request, if there is one, that
// the commits run pushed are unfinished. It never opens one.
func (e *Engine) postUnfinished(ctx context.Context, c gh.Card, run *runner.State) error {
	if run.Lane != lane.Building || !stoppedEarly(run) || run.Outcome == nil || !run.Outcome.Pushed {
		return nil
	}
	pr, err := e.GitHub.FindPR(ctx, c.Issue.Repo, branchOf(c, run))
	if err != nil || pr == nil || pr.State != "open" {
		return err
	}
	why := "ran out of time"
	if run.Outcome.UsageLimit {
		why = "hit the Claude usage limit"
	}
	last := ""
	switch {
	case run.Outcome.Saved && run.Outcome.Uncommitted:
		last = " The last one holds some of the changes that were not committed when the run stopped, and may not build."
	case run.Outcome.Saved:
		last = " The last one holds changes that were not committed when the run stopped, and may not build."
	}
	err = e.postOnce(ctx, c.Issue.Repo, pr.Number, "run", run.ID, fmt.Sprintf(
		"The building run %s, so the commits it just pushed here are unfinished.%s\n\n%s", why, last, e.logsLink(run)))
	if gh.IsRefused(err) {
		// A locked pull request, for example. The issue has the comment that matters.
		e.Log.WarnContext(ctx, "GitHub refused the comment about unfinished commits", "issue", c.Issue.Number, "pr", pr.Number, "err", err)
		return nil
	}
	return err
}

// stoppedEarly reports whether run was stopped at its time limit or at the
// Claude usage limit.
func stoppedEarly(run *runner.State) bool {
	return run.TimedOut || run.Outcome != nil && run.Outcome.UsageLimit
}

// savedWork says, for a comment, what became of the work of a Building run that
// was stopped early. It is empty for any other run: only Building pushes. Like
// failureReason, it can carry text the agent wrote, so that is escaped.
func savedWork(c gh.Card, run *runner.State) string {
	if !stoppedEarly(run) || run.Lane != lane.Building {
		return ""
	}
	o := run.Outcome
	if o == nil {
		return "It never reported back, so any commits it made may not have been pushed."
	}
	because := func(reason string) string { return ": " + strings.TrimSuffix(escapeMarkers(reason), ".") + "." }
	var said string
	switch {
	case o.Error != "":
		said = "Its commits were not pushed" + because(o.Error)
	case o.Pushed:
		branch := branchOf(c, run)
		said = fmt.Sprintf("The branch [`%s`](https://github.com/%s/tree/%s) holds its unfinished work.", branch, c.Issue.Repo, branch)
	default:
		said = "It committed nothing new, so nothing was pushed."
	}
	switch {
	case o.Saved && o.Uncommitted:
		said += " The last commit there holds some of the changes it hadn't committed, and may not build. The rest could not be saved."
	case o.Saved:
		said += " The last commit there holds the changes it hadn't committed, which may not build."
	case o.Uncommitted && o.SaveError != "":
		said += " Uncommitted changes were dropped" + because(o.SaveError)
	case o.Uncommitted:
		said += " Uncommitted changes were dropped."
	}
	return said
}

// prefixed is s after prefix, or "" when s is empty.
func prefixed(prefix, s string) string {
	if s == "" {
		return ""
	}
	return prefix + s
}

func (e *Engine) rawFailureReason(run *runner.State) string {
	switch {
	case run.TimedOut:
		return "it timed out after " + e.timeLimit(run) + "."
	case run.Outcome != nil && run.Outcome.Error != "":
		return run.Outcome.Error
	case run.Reason != "":
		return run.Reason
	case wrongKind(run):
		return fmt.Sprintf("it returned a result of the wrong kind for its lane, %q", run.Outcome.Result.Kind)
	default:
		return "it ended without reporting a result"
	}
}

type runMarker struct {
	ID string `json:"id"`
}

// postOnce comments on issue or PR n unless orthanc already posted a comment of
// this kind for this run. The kind is that of the marker it leaves. The comment
// when a run starts has a kind of its own, "launch", or it would stop the "run"
// one when it ends.
func (e *Engine) postOnce(ctx context.Context, repo string, n int, kind, runID, body string, extra ...string) error {
	comments, err := e.GitHub.Comments(ctx, repo, n)
	if err != nil {
		return err
	}
	for _, c := range comments {
		var m runMarker
		if ok, _ := marker.Decode(c.Body, kind, &m); ok && m.ID == runID && e.isSelf(c.Author) {
			return nil
		}
	}
	_, err = e.GitHub.CreateComment(ctx, repo, n, strings.Join(append([]string{body, marker.MustEncode(kind, runMarker{ID: runID})}, extra...), "\n\n"))
	return err
}

// upsertPlan writes body, a plan or a split, as the issue's one plan comment.
func (e *Engine) upsertPlan(ctx context.Context, repo string, n int, body string) error {
	comments, err := e.GitHub.Comments(ctx, repo, n)
	if err != nil {
		return err
	}
	if c, _, ok := e.planComment(comments); ok {
		return e.GitHub.UpdateComment(ctx, repo, c.ID, body)
	}
	_, err = e.GitHub.CreateComment(ctx, repo, n, body)
	return err
}

// branchOf is the branch run worked on.
func branchOf(c gh.Card, run *runner.State) string {
	if run.Branch != "" {
		return run.Branch
	}
	return BranchName(c.Issue.Number, c.Issue.Title)
}

func (e *Engine) postPR(ctx context.Context, c gh.Card, run *runner.State, summary string) error {
	repo := c.Issue.Repo
	branch := branchOf(c, run)
	pr, err := e.GitHub.FindPR(ctx, repo, branch)
	if err != nil {
		return err
	}
	checks := remainingChecks(run)
	if pr != nil && pr.State == "open" {
		// A poll that failed later on repeats this. Changing the description again
		// would undo what people did to it since.
		if done, err := e.openedOrTold(ctx, c, pr, run.ID); done || err != nil {
			return err
		}
		note, err := e.updateChecks(ctx, c, pr, checks)
		if err != nil {
			return err
		}
		lead := "Pushed new commits:"
		switch {
		case !run.Outcome.Pushed && checks == nil:
			lead = "The building run made no new commits, so this pull request is unchanged. It said:"
		case !run.Outcome.Pushed:
			lead = "The building run made no new commits. It said:"
		}
		err = e.postOnce(ctx, repo, pr.Number, "run", run.ID, lead+"\n\n"+summary+prefixed("\n\n", note)+"\n\n"+e.logsLink(run))
		if !gh.IsRefused(err) {
			return err
		}
		// A locked pull request, for example. The commits are there, so the card can
		// go on, but the summary has to be somewhere. Its first words name the lane
		// for the card's total; see laneIn.
		e.Log.WarnContext(ctx, "GitHub refused the summary on the pull request, so it goes on the issue", "issue", c.Issue.Number, "pr", pr.Number, "err", err)
		did := fmt.Sprintf("pushed new commits to #%d", pr.Number)
		switch {
		case !run.Outcome.Pushed && checks == nil:
			did = fmt.Sprintf("made no new commits, so #%d is unchanged", pr.Number)
		case !run.Outcome.Pushed:
			did = "made no new commits"
		}
		return e.postOnce(ctx, repo, c.Issue.Number, "run", run.ID, fmt.Sprintf(
			"The building run %s. GitHub refused a comment on #%d, so this is what it said:\n\n%s\n\n%s", did, pr.Number, escapeMarkers(summary)+prefixed("\n\n", note), e.logsLink(run)))
	}
	if !run.Outcome.Pushed && (pr != nil || !run.Outcome.Ahead) {
		// It was open when the lane was decided. The next poll decides again.
		return fmt.Errorf("the pull request for %s is no longer open", branch)
	}
	if checks == nil {
		// The run was given the last pull request's list and said nothing about it.
		// Only an empty list says that nothing remains.
		if s, ok := e.listOn(pr); ok {
			checks = unticked(s.list)
		}
	}
	base, err := e.GitHub.DefaultBranch(ctx, repo)
	if err != nil {
		return err
	}
	_, err = e.GitHub.CreatePR(ctx, repo, gh.NewPR{
		Title: c.Issue.Title,
		Head:  branch,
		Base:  base,
		Body:  prText{repo, c.Issue.Number}.create(summary, e.logsLink(run)+"\n\n"+marker.MustEncode("run", runMarker{ID: run.ID}), checks),
	})
	return err
}

// retryMarker records that orthanc retried a failed run: which run failed,
// and in which lane. Its comment's time, against the card's last move, tells
// whether a later failure is the second.
type retryMarker struct {
	Run  string    `json:"run"`
	Lane lane.Lane `json:"lane"`
}

// retried reports whether orthanc already retried a failure in run's lane
// since the card last moved. Only orthanc's own markers count, and a marker
// for run itself doesn't: that is a crash between the retry comment and the
// new Job, and the retry is still owed.
func (e *Engine) retried(ctx context.Context, c gh.Card, run *runner.State) (bool, error) {
	comments, err := e.GitHub.Comments(ctx, c.Issue.Repo, c.Issue.Number)
	if err != nil {
		return false, err
	}
	return e.retriedSince(c, run.Lane, run.ID, comments), nil
}

// retriedSince reports whether orthanc has retried a failure in l since the card
// last moved, other than that of the run except.
func (e *Engine) retriedSince(c gh.Card, l lane.Lane, except string, comments []gh.Comment) bool {
	var since time.Time
	if c.LastMove != nil {
		since = c.LastMove.At
	}
	for _, cm := range comments {
		var m retryMarker
		if e.decodeLast(cm, "retry", &m) && m.Lane == l && m.Run != except && cm.CreatedAt.After(since) {
			return true
		}
	}
	return false
}

// deadline is the time limit for a run in l: its setting, else the default,
// never above runner.MaxDeadline.
func (e *Engine) deadline(l lane.Lane) time.Duration {
	d := e.Timeouts[l]
	if d <= 0 {
		d = runner.DefaultDeadline
	}
	return min(d, runner.MaxDeadline)
}

// timeLimit is the limit run had, for a comment: its Job's own, else its lane's.
func (e *Engine) timeLimit(run *runner.State) string {
	return formatDuration(cmp.Or(run.Deadline, e.deadline(run.Lane)))
}

// formatDuration renders 45m0s as 45m.
func formatDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	return s
}

// logsLink says where to read a run's logs. With a LogsURL it fills the
// template's {job}, {from} and {to} tokens and nothing else: the template is
// stored already URL-encoded, so the values (a DNS-safe name and epoch
// milliseconds) need no escaping and no other brace is touched. {to} is a minute
// from now: the link is written before the run is retired, and the line that
// says how the run finished is logged after.
func (e *Engine) logsLink(run *runner.State) string {
	if e.LogsURL == "" {
		return e.logsByName(run.Issue, run.ID)
	}
	url := strings.NewReplacer(
		"{job}", runner.JobName(run.Issue, run.ID),
		"{from}", logsFrom(run.Created),
		"{to}", strconv.FormatInt(e.now().Add(time.Minute).UnixMilli(), 10),
	).Replace(e.LogsURL)
	return "[Logs](" + url + ")"
}

// liveLink says where to follow the logs of a run launched at the given time.
// It fills the LiveURL's {job} and {from} the way logsLink does; the template
// has its own end time. It doesn't fall back to LogsURL, whose range would end
// at the launch.
func (e *Engine) liveLink(r *runner.Run, launched time.Time) string {
	if e.LiveURL == "" {
		return e.logsByName(r.Issue, r.ID)
	}
	url := strings.NewReplacer("{job}", runner.JobName(r.Issue, r.ID), "{from}", logsFrom(launched)).Replace(e.LiveURL)
	return "[Live logs](" + url + ")"
}

// logsByName names a run's Job, for when no link template is set.
func (e *Engine) logsByName(issue int, id string) string {
	return fmt.Sprintf("Logs: Job `%s` in namespace `%s`.", runner.JobName(issue, id), e.Namespace)
}

// logsFrom is where a link's time range starts, in epoch milliseconds: a minute
// before the run did.
func logsFrom(start time.Time) string {
	return strconv.FormatInt(start.Add(-time.Minute).UnixMilli(), 10)
}

// recordFinished reports a run that has just been retired or cancelled. It is
// called only after that succeeded, and it succeeds once for a run, so each is
// counted once however many polls its handling took. The line it logs is read by
// charts/orthanc/dashboards/live.json, and holds nothing the agent wrote.
func (e *Engine) recordFinished(run *runner.State, cancelled bool) {
	if run == nil {
		return
	}
	outcome := endLabel(run, cancelled)
	e.Log.Info("run finished", "job_name", runner.JobName(run.Issue, run.ID), "lane", strings.ToLower(string(run.Lane)), "outcome", outcome)
	if e.Metrics == nil {
		return
	}
	var usage *agentrun.Usage
	if run.Outcome != nil {
		usage = run.Outcome.Usage
	}
	e.Metrics.RunFinished(run.Lane, outcome, run.Model, run.Tier, e.lengthOf(run, cancelled), usage)
}

// lengthOf is how long run took. A cancelled one ends now.
func (e *Engine) lengthOf(run *runner.State, cancelled bool) time.Duration {
	end := run.Finished
	if cancelled || end.IsZero() {
		end = e.now()
	}
	return max(end.Sub(startOf(run)), 0)
}

// endLabel is outcomeLabel, or cancelled for a run that was stopped.
func endLabel(run *runner.State, cancelled bool) string {
	if cancelled {
		return outcomeCancelled
	}
	return outcomeLabel(run)
}

// The outcomes of a run, as the metrics and the log name them.
const (
	outcomePlan       = "plan"
	outcomeTickets    = "tickets"
	outcomeRefinement = "refinement"
	outcomeSummary    = "summary"
	outcomeQuestion   = "question"
	outcomeNoChanges  = "no_changes"

	// These ended without a result to handle.
	outcomeFailed     = "failed"
	outcomeTimedOut   = "timed_out"
	outcomeUsageLimit = "usage_limit" // it hit the Claude usage limit
	outcomeCancelled  = "cancelled"
)

// Outcomes lists every outcome. charts/orthanc/outcomes.json ships the same list.
var Outcomes = []string{
	outcomePlan, outcomeTickets, outcomeRefinement, outcomeSummary, outcomeQuestion, outcomeNoChanges,
	outcomeFailed, outcomeTimedOut, outcomeUsageLimit, outcomeCancelled,
}

// outcomeLabel names how a finished run ended, for the metrics and the log.
func outcomeLabel(r *runner.State) string {
	o := r.Outcome
	switch {
	case o != nil && o.UsageLimit:
		return outcomeUsageLimit
	case r.TimedOut:
		return outcomeTimedOut
	case isFailure(r):
		return outcomeFailed
	case o.Result.Kind == agentrun.Question:
		return outcomeQuestion
	case r.Lane == lane.Refining:
		return outcomeRefinement
	case o.Result.Kind == agentrun.Tickets:
		return outcomeTickets
	case r.Lane == lane.Planning:
		return outcomePlan
	case o.Pushed:
		return outcomeSummary
	default:
		return outcomeNoChanges
	}
}

// cfgState is what one poll learned of a repo's settings.
type cfgState struct {
	loaded repoconfig.Loaded
	known  bool // false when GitHub could not be asked
}

type cfgKey struct{}

// loadConfigs reads each repo's settings once per poll, so every launch in it
// shares one commit's settings. It reports the validity gauge and logs an
// invalid file, or a prompt file that is missing, once per config SHA.
func (e *Engine) loadConfigs(ctx context.Context, views []controller.View) map[string]cfgState {
	out := map[string]cfgState{}
	if e.Repos == nil {
		return out
	}
	for _, v := range views {
		repo := v.Card.Issue.Repo
		k := strings.ToLower(repo)
		if _, ok := out[k]; ok {
			continue
		}
		l, err := e.Repos.Load(ctx, repo)
		if err != nil {
			e.Log.ErrorContext(ctx, "read repo config; no new runs start in this repo until it can be read", "repo", repo, "err", err)
			out[k] = cfgState{}
			continue
		}
		out[k] = cfgState{loaded: l, known: true}
		if e.Metrics != nil {
			e.Metrics.RepoConfigValid(repo, l.Err == nil)
		}
		if l.Err != nil && e.firstTime(k, "invalid", l.SHA) {
			e.Log.ErrorContext(ctx, "invalid repo config", "repo", repo, "sha", l.SHA, "err", l.Err)
		}
		if len(l.MissingPrompts) > 0 && e.firstTime(k, "prompt", l.SHA) {
			e.Log.WarnContext(ctx, "repo prompt not found; using the built-in prompt alone", "repo", repo, "sha", l.SHA, "files", l.MissingPrompts)
		}
	}
	return out
}

// firstTime reports whether kind has not been logged for repo at sha, and
// records it. It is memory only: after a restart the message is logged once
// more, which is harmless.
func (e *Engine) firstTime(repo, kind, sha string) bool {
	e.logMu.Lock()
	defer e.logMu.Unlock()
	if e.logged == nil {
		e.logged = map[string]string{}
	}
	k := repo + "|" + kind
	if e.logged[k] == sha {
		return false
	}
	e.logged[k] = sha
	return true
}

// configOf is the settings loaded for repo at the start of this poll: the
// defaults when none were loaded or the file is invalid.
func configOf(ctx context.Context, repo string) repoconfig.Loaded {
	m, _ := ctx.Value(cfgKey{}).(map[string]cfgState)
	st := m[strings.ToLower(repo)]
	if st.loaded.Err != nil {
		return repoconfig.Loaded{SHA: st.loaded.SHA}
	}
	return st.loaded
}

// modelFor is the model and effort for a run in l on repo. The repo's settings go
// first, each by itself. A build's others come from its tier t.
func (e *Engine) modelFor(ctx context.Context, repo string, l lane.Lane, t tier.Tier) (model, effort string) {
	models, efforts := e.Models, e.Efforts
	if models == nil {
		models = DefaultModels
	}
	if efforts == nil {
		efforts = DefaultEfforts
	}
	def := tier.Setting{Model: models[l], Effort: efforts[l]}
	if l == lane.Building {
		def = e.tiers()[t]
	}
	s := configOf(ctx, repo).Settings
	return s.Model(l, def.Model), s.Effort(l, def.Effort)
}

// configBlocks says why no run may start in repo, or "" when one may.
func (e *Engine) configBlocks(ctx context.Context, repo string) string {
	if e.Repos != nil {
		m, _ := ctx.Value(cfgKey{}).(map[string]cfgState)
		st := m[strings.ToLower(repo)]
		switch {
		case !st.known:
			return "repo config unavailable"
		case st.loaded.Err != nil:
			return "invalid repo config"
		}
	}
	if e.Lab != nil {
		if ls := labOf(ctx, repo); ls.err != nil {
			return "lab context unavailable"
		}
	}
	return ""
}

type labKey struct{}

// labState is what one poll learned of the lab context for a repo.
type labState struct {
	loaded labcontext.Loaded
	err    error
}

// loadLabs reads the lab context once per poll for each repo on the board, so
// every launch shares one commit's files. A failure holds back launches in the
// repo (see configBlocks), and is logged once per error. The log carries the
// repo and the error, never a file's content.
func (e *Engine) loadLabs(ctx context.Context, views []controller.View) map[string]labState {
	out := map[string]labState{}
	if e.Lab == nil {
		return out
	}
	for _, v := range views {
		repo := v.Card.Issue.Repo
		k := strings.ToLower(repo)
		if _, ok := out[k]; ok {
			continue
		}
		l, err := e.Lab.Load(ctx, repo)
		out[k] = labState{loaded: l, err: err}
		if err != nil && e.firstTime(k, "lab", err.Error()) {
			e.Log.ErrorContext(ctx, "read the lab context; no new runs start in this repo until it can be read", "repo", repo, "err", err)
		}
	}
	return out
}

func labOf(ctx context.Context, repo string) labState {
	m, _ := ctx.Value(labKey{}).(map[string]labState)
	return m[strings.ToLower(repo)]
}

// repoName is the name part of owner/name.
func repoName(repo string) string {
	_, name, _ := strings.Cut(repo, "/")
	return name
}
