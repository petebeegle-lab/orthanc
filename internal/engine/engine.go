package engine

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/controller"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/runner"
	"github.com/petebeegle-lab/orthanc/internal/trust"
)

// DefaultModels are the Claude models for the agent lanes (docs/decisions.md,
// "Claude Code headless, on a subscription token").
var DefaultModels = map[lane.Lane]string{
	lane.Planning: "claude-opus-5-5",
	lane.Building: "claude-sonnet-5-5",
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
	CreatePR(ctx context.Context, repo string, p gh.NewPR) (gh.PR, error)
}

// Runs starts and inspects agent runs.
type Runs interface {
	Launch(ctx context.Context, r runner.Run) (runner.Run, error)
	Get(ctx context.Context, id string) (runner.State, error)
	Cancel(ctx context.Context, id string) error
	All(ctx context.Context) ([]runner.State, error)
}

// Engine is the controller's Observer that acts on the board.
type Engine struct {
	GitHub GitHub
	Runs   Runs
	Trust  trust.Allowlist
	Self   string // the App's bot login
	Log    *slog.Logger
	Models map[lane.Lane]string // defaults to DefaultModels
	// Timeouts are each lane's run time limit; a missing lane gets
	// runner.DefaultDeadline, and nothing runs longer than runner.MaxDeadline.
	Timeouts map[lane.Lane]time.Duration
	// LogsURL is a template for a link to a run's logs; see logsLink.
	LogsURL string
	// Namespace is where Jobs run; it names the logs when LogsURL is unset.
	Namespace string
	// Now defaults to time.Now.
	Now func() time.Time
}

// Observe handles every card on a freshly polled board.
func (e *Engine) Observe(ctx context.Context, _ config.Board, board gh.Board, views []controller.View) {
	runs, err := e.Runs.All(ctx)
	if err != nil {
		e.Log.ErrorContext(ctx, "list runs", "err", err)
		return
	}
	latest := map[string]runner.State{}
	for _, st := range runs {
		k := key(st.Repo, st.Issue)
		if cur, ok := latest[k]; !ok || st.Created.After(cur.Created) {
			latest[k] = st
		}
	}
	for _, v := range views {
		c := v.Card
		var run *runner.State
		if st, ok := latest[key(c.Issue.Repo, c.Issue.Number)]; ok {
			if st.Done() {
				if st, err = e.Runs.Get(ctx, st.ID); err != nil {
					e.Log.ErrorContext(ctx, "read run", "issue", c.Issue.Number, "run", st.ID, "err", err)
					continue
				}
			}
			run = &st
		}
		var actor string
		if c.LastMove != nil {
			actor = c.LastMove.Actor
		}
		in := Input{
			Lane:   lane.Lane(c.Lane),
			Closed: c.Issue.State == "CLOSED",
			Mover:  MoverOf(actor, c.LastMove != nil, e.Self, e.Trust.Allows),
			Run:    run,
		}
		if run != nil && !in.Closed && run.Done() && in.Lane == run.Lane && isFailure(run) {
			retried, err := e.retried(ctx, c, run)
			if err != nil {
				e.Log.ErrorContext(ctx, "read comments; will retry next poll", "issue", c.Issue.Number, "err", err)
				continue
			}
			in.Retried = retried
		}
		actions := Decide(in)
		if len(actions) == 0 {
			continue
		}
		e.Log.InfoContext(ctx, "acting", "issue", c.Issue.Number, "lane", c.Lane, "mover", in.Mover.String(), "actions", fmt.Sprint(actions))
		if err := e.execute(ctx, board, c, run, actions); err != nil {
			e.Log.ErrorContext(ctx, "action failed; will retry next poll", "issue", c.Issue.Number, "err", err)
		}
	}
}

func key(repo string, n int) string { return fmt.Sprintf("%s#%d", strings.ToLower(repo), n) }

func (e *Engine) execute(ctx context.Context, board gh.Board, c gh.Card, run *runner.State, actions []Action) error {
	for _, a := range actions {
		var err error
		switch a.Kind {
		case Move:
			err = e.move(ctx, board, c, a.Lane)
		case Launch:
			err = e.launch(ctx, c, a.Lane)
		case CancelRun, DeleteRun:
			err = e.Runs.Cancel(ctx, run.ID)
			if errors.Is(err, runner.ErrNoRun) {
				err = nil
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
	HasPlan                         bool
}

func (e *Engine) launch(ctx context.Context, c gh.Card, l lane.Lane) error {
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
	if plan, ok := e.plan(comments); ok {
		files["plan.md"] = plan
	}
	branch := BranchName(n, c.Issue.Title)
	_, hasPlan := files["plan.md"]
	var prompt bytes.Buffer
	data := promptData{Repo: repo, Title: c.Issue.Title, Branch: branch, ResultFile: agentrun.ResultFile, Number: n, HasPlan: hasPlan}
	if err := prompts.ExecuteTemplate(&prompt, strings.ToLower(string(l))+".md", data); err != nil {
		return err
	}
	models := e.Models
	if models == nil {
		models = DefaultModels
	}
	r, err := e.Runs.Launch(ctx, runner.Run{
		Repo: repo, Issue: n, Lane: l, Model: models[l],
		Deadline: e.deadline(l),
		Base:     base, Branch: branch, Push: l == lane.Building,
		Prompt: prompt.String(), Context: files,
	})
	if err != nil {
		return err
	}
	e.Log.InfoContext(ctx, "launched", "issue", n, "lane", l, "run", r.ID, "branch", branch)
	return nil
}

// issueContext renders the issue and its trusted comments. Text by anyone off
// the allowlist, and orthanc's own comments, are left out.
func (e *Engine) issueContext(is gh.Issue, comments []gh.Comment) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s (#%d)\n\n", is.Title, is.Number)
	if e.Trust.Allows(is.Author) {
		b.WriteString(strings.TrimSpace(is.Body) + "\n")
	} else {
		b.WriteString("(The issue's description is left out: its author is not on orthanc's allowlist.)\n")
	}
	var shown int
	for _, cm := range comments {
		if !e.Trust.Allows(cm.Author) {
			continue
		}
		if shown == 0 {
			b.WriteString("\n## Comments\n")
		}
		shown++
		fmt.Fprintf(&b, "\n### %s, %s\n\n%s\n", cm.Author, cm.CreatedAt.UTC().Format(time.RFC3339), strings.TrimSpace(cm.Body))
	}
	return b.String()
}

type planMarker struct {
	Run string `json:"run"`
}

// plan returns orthanc's current plan comment, without its markers and footer.
func (e *Engine) plan(comments []gh.Comment) (string, bool) {
	for i := len(comments) - 1; i >= 0; i-- {
		c := comments[i]
		if !e.isSelf(c.Author) {
			continue
		}
		if ok, _ := marker.Decode(c.Body, "plan", new(planMarker)); ok {
			body, _, _ := strings.Cut(marker.Strip(c.Body), planFooter)
			return strings.TrimSpace(strings.TrimPrefix(body, planHeader)), true
		}
	}
	return "", false
}

func (e *Engine) isSelf(login string) bool {
	return MoverOf(login, true, e.Self, func(string) bool { return false }) == Self
}

const (
	planHeader = "## Plan"
	planFooter = "\n---\n"
)

func (e *Engine) post(ctx context.Context, c gh.Card, run *runner.State, kind PostKind) error {
	repo, n := c.Issue.Repo, c.Issue.Number
	body := ""
	if run.Outcome != nil && run.Outcome.Result != nil {
		body = strings.TrimSpace(run.Outcome.Result.Body)
	}
	switch kind {
	case PostPlan:
		return e.upsertPlan(ctx, repo, n, run.ID, body)
	case PostPR:
		return e.postPR(ctx, c, run, body)
	case PostQuestion:
		return e.postOnce(ctx, repo, n, run.ID, fmt.Sprintf(
			"**The %s run has a question** and stopped until it's answered:\n\n%s\n\nAnswer in a comment, then drag the card back to **%s**.",
			strings.ToLower(string(run.Lane)), body, run.Lane))
	case PostNoChanges:
		return e.postOnce(ctx, repo, n, run.ID, fmt.Sprintf(
			"The building run finished without committing anything, so there is no pull request. It said:\n\n%s\n\nDrag the card back to **Building** to try again.", body))
	case PostRetry:
		return e.postOnce(ctx, repo, n, run.ID, fmt.Sprintf(
			"The %s run failed: %s\n\nRetrying once. %s",
			strings.ToLower(string(run.Lane)), e.failureReason(run), e.logsLink(run)),
			marker.MustEncode("retry", retryMarker{Run: run.ID, Lane: run.Lane}))
	case PostFailure:
		return e.postOnce(ctx, repo, n, run.ID, fmt.Sprintf(
			"The %s run failed: %s\n\n%s\n\nDrag the card back to **%s** to try again.",
			strings.ToLower(string(run.Lane)), e.failureReason(run), e.logsLink(run), run.Lane))
	case PostLate:
		what := body
		if what == "" {
			what = "It failed: " + e.failureReason(run)
		}
		return e.postOnce(ctx, repo, n, run.ID, fmt.Sprintf(
			"The %s run finished after the card moved to **%s**, so the card stays where you put it. Its result:\n\n%s",
			strings.ToLower(string(run.Lane)), c.Lane, what))
	case PostCancelled:
		return e.postOnce(ctx, repo, n, run.ID, fmt.Sprintf(
			"Stopped the %s run: the card moved to **%s**.", strings.ToLower(string(run.Lane)), c.Lane))
	}
	return fmt.Errorf("unknown post kind %d", kind)
}

func (e *Engine) failureReason(run *runner.State) string {
	switch {
	case strings.Contains(run.Reason, "DeadlineExceeded"):
		return "it timed out after " + formatDuration(e.deadline(run.Lane)) + "."
	case run.Outcome != nil && run.Outcome.Error != "":
		return run.Outcome.Error
	case run.Reason != "":
		return run.Reason
	default:
		return "it ended without reporting a result"
	}
}

type runMarker struct {
	ID string `json:"id"`
}

// postOnce comments on issue or PR n unless orthanc already posted for this run.
func (e *Engine) postOnce(ctx context.Context, repo string, n int, runID, body string, extra ...string) error {
	comments, err := e.GitHub.Comments(ctx, repo, n)
	if err != nil {
		return err
	}
	for _, c := range comments {
		var m runMarker
		if ok, _ := marker.Decode(c.Body, "run", &m); ok && m.ID == runID && e.isSelf(c.Author) {
			return nil
		}
	}
	_, err = e.GitHub.CreateComment(ctx, repo, n, strings.Join(append([]string{body, marker.MustEncode("run", runMarker{ID: runID})}, extra...), "\n\n"))
	return err
}

func (e *Engine) upsertPlan(ctx context.Context, repo string, n int, runID, plan string) error {
	body := fmt.Sprintf("%s\n\n%s\n%sTo change it, comment and drag the card back to **Planning**. To approve it, drag the card to **Building**.\n\n%s",
		planHeader, plan, planFooter, marker.MustEncode("plan", planMarker{Run: runID}))
	comments, err := e.GitHub.Comments(ctx, repo, n)
	if err != nil {
		return err
	}
	for i := len(comments) - 1; i >= 0; i-- {
		c := comments[i]
		if ok, _ := marker.Decode(c.Body, "plan", new(planMarker)); ok && e.isSelf(c.Author) {
			return e.GitHub.UpdateComment(ctx, repo, c.ID, body)
		}
	}
	_, err = e.GitHub.CreateComment(ctx, repo, n, body)
	return err
}

func (e *Engine) postPR(ctx context.Context, c gh.Card, run *runner.State, summary string) error {
	repo := c.Issue.Repo
	branch := run.Branch
	if branch == "" {
		branch = BranchName(c.Issue.Number, c.Issue.Title)
	}
	pr, err := e.GitHub.FindPR(ctx, repo, branch)
	if err != nil {
		return err
	}
	if pr != nil && pr.State == "open" {
		return e.postOnce(ctx, repo, pr.Number, run.ID, "Pushed new commits:\n\n"+summary)
	}
	base, err := e.GitHub.DefaultBranch(ctx, repo)
	if err != nil {
		return err
	}
	_, err = e.GitHub.CreatePR(ctx, repo, gh.NewPR{
		Title: c.Issue.Title,
		Head:  branch,
		Base:  base,
		Body:  fmt.Sprintf("%s\n\nCloses #%d\n\n%s", summary, c.Issue.Number, marker.MustEncode("run", runMarker{ID: run.ID})),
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
	var since time.Time
	if c.LastMove != nil {
		since = c.LastMove.At
	}
	for _, cm := range comments {
		var m retryMarker
		if ok, _ := marker.Decode(cm.Body, "retry", &m); ok && e.isSelf(cm.Author) &&
			m.Lane == run.Lane && m.Run != run.ID && cm.CreatedAt.After(since) {
			return true, nil
		}
	}
	return false, nil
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
// milliseconds) need no escaping and no other brace is touched.
func (e *Engine) logsLink(run *runner.State) string {
	job := runner.JobName(run.Issue, run.ID)
	if e.LogsURL == "" {
		return fmt.Sprintf("Logs: Job `%s` in namespace `%s`.", job, e.Namespace)
	}
	now := time.Now
	if e.Now != nil {
		now = e.Now
	}
	url := strings.NewReplacer(
		"{job}", job,
		"{from}", strconv.FormatInt(run.Created.Add(-time.Minute).UnixMilli(), 10),
		"{to}", strconv.FormatInt(now().UnixMilli(), 10),
	).Replace(e.LogsURL)
	return "[Logs](" + url + ")"
}
