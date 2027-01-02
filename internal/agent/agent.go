// Package agent is the code inside an agent Job. Its four steps run as
// separate containers, in order:
//
//   - Prepare clones the repository and checks out the run's branch. It holds
//     the push token, if the repository needs one to clone.
//   - RunSetup runs the image's setup script: dependencies, no token.
//   - RunClaude runs Claude Code in the clone. It holds no GitHub token.
//   - Finish reads the agent's result and pushes its commits. It holds the
//     push token, and trusts nothing the agent could have changed: it drops a
//     result that holds a credential, copies the commits into a fresh
//     repository with a clean config and no hooks, checks them there, and
//     pushes only to the one branch the controller named.
//
// See docs/decisions.md, "Each run is a Job, and the agent only changes code".
package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

// Config is a run's settings, read from the environment in the pod.
type Config struct {
	Remote     string // repository URL
	Base       string // branch new work starts from
	Branch     string // the only branch this run may push
	RepoDir    string
	ResultFile string
	StatusFile string // where RunClaude records a usage limit or a timeout; Finish reads it
	ScratchDir string
	TokenFile  string // optional; read by Prepare and Finish only
	GitName    string
	GitEmail   string
	Push       bool
	WriteDir   string        // the one directory this run may change; "" means no path check
	Secrets    []string      // values that must never be pushed or reported
	StopAt     time.Time     // when RunClaude stops Claude; zero means never
	StopGrace  time.Duration // how long a stopped Claude gets to exit; 0 means 10 seconds
	// SaveUnfinished keeps the work of a run stopped at either limit: RunClaude
	// commits what is left, and Finish pushes at the usage limit too.
	SaveUnfinished bool
	SaveTimeout    time.Duration // the most that commit may take; 0 means 30 seconds
}

// ConfigFromEnv reads the Config the controller set on the pod.
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	c := Config{
		Remote:     getenv(agentrun.EnvRemote),
		Base:       getenv(agentrun.EnvBase),
		Branch:     getenv(agentrun.EnvBranch),
		RepoDir:    agentrun.RepoDir,
		ResultFile: agentrun.ResultFile,
		StatusFile: agentrun.ClaudeStatusFile,
		ScratchDir: agentrun.ScratchDir,
		TokenFile:  agentrun.TokenFile,
		GitName:    getenv(agentrun.EnvGitName),
		GitEmail:   getenv(agentrun.EnvGitEmail),
		Push:       getenv(agentrun.EnvPush) == "true",

		SaveUnfinished: getenv(agentrun.EnvSaveUnfinished) == "true",
	}
	if v := getenv(agentrun.EnvStopAt); v != "" {
		at, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return Config{}, fmt.Errorf("%s: %w", agentrun.EnvStopAt, err)
		}
		c.StopAt = at
	}
	if v := getenv(agentrun.EnvWriteDir); v != "" {
		if !fs.ValidPath(v) || v == "." {
			return Config{}, fmt.Errorf("%s: %q is not a clean relative directory", agentrun.EnvWriteDir, v)
		}
		c.WriteDir = v
	}
	if t := getenv(agentrun.EnvClaudeToken); t != "" {
		c.Secrets = append(c.Secrets, t)
	}
	var missing []string
	for name, v := range map[string]string{agentrun.EnvRemote: c.Remote, agentrun.EnvBase: c.Base, agentrun.EnvBranch: c.Branch} {
		if v == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return Config{}, fmt.Errorf("missing environment: %s", strings.Join(missing, ", "))
	}
	return c, nil
}

// token returns the push token, or "" when there is none.
func (c Config) token() (string, error) {
	if c.TokenFile == "" {
		return "", nil
	}
	b, err := os.ReadFile(c.TokenFile)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// gitEnv is a locked-down environment for git: no system or global config,
// no prompts, and the token (if any) as an HTTP header that is never written
// to a config file or a command line.
func gitEnv(token string) []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.TempDir(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
	}
	if token != "" {
		basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
		env = append(env, "GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=http.extraHeader",
			"GIT_CONFIG_VALUE_0=Authorization: Basic "+basic)
	}
	return env
}

type gitRunner struct {
	env []string
	log io.Writer
	// warnings gets what a command that succeeded wrote to stderr; nil drops it.
	// A command that failed has it in its error.
	warnings io.Writer
}

// run executes git in dir with hooks disabled and returns trimmed stdout.
func (g gitRunner) run(ctx context.Context, dir string, args ...string) (string, error) {
	var stdout bytes.Buffer
	if err := g.stream(ctx, dir, nil, &stdout, args...); err != nil {
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}

// stream executes git in dir with hooks disabled, reading stdin and writing its
// output to stdout as it comes. Use it when the output may not fit in memory.
func (g gitRunner) stream(ctx context.Context, dir string, stdin io.Reader, stdout io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Dir = dir
	cmd.Env = g.env
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, &stderr
	// A command git started, such as a filter, can outlive it and hold its output
	// open. Don't wait for that.
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git %s: %w: %s", subcommand(args), err, strings.TrimSpace(stderr.String()))
	}
	if g.warnings != nil {
		_, _ = g.warnings.Write(stderr.Bytes())
	}
	return nil
}

// subcommand is the first of args that isn't one of git's own options.
func subcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "-c":
			i++ // its value
		case !strings.HasPrefix(args[i], "-"):
			return args[i]
		}
	}
	return ""
}

// remoteHas reports whether the remote has branch.
func (g gitRunner) remoteHas(ctx context.Context, dir, remote, branch string) (bool, error) {
	out, err := g.run(ctx, dir, "ls-remote", "--heads", remote, "refs/heads/"+branch)
	if err != nil {
		return false, err
	}
	return out != "", nil
}

// Prepare clones the repository into cfg.RepoDir and checks out cfg.Branch:
// the existing remote branch if there is one, else a new branch from cfg.Base.
func Prepare(ctx context.Context, cfg Config, log io.Writer) error {
	token, err := cfg.token()
	if err != nil {
		return err
	}
	g := gitRunner{env: gitEnv(token), log: log}
	parent := filepath.Dir(cfg.RepoDir)
	if _, err := g.run(ctx, parent, "clone", "--no-tags", "--quiet", cfg.Remote, cfg.RepoDir); err != nil {
		return err
	}
	exists, err := g.remoteHas(ctx, cfg.RepoDir, "origin", cfg.Branch)
	if err != nil {
		return err
	}
	start := "origin/" + cfg.Base
	if exists {
		start = "origin/" + cfg.Branch
	}
	if _, err := g.run(ctx, cfg.RepoDir, "checkout", "--quiet", "-B", cfg.Branch, start); err != nil {
		return err
	}
	for k, v := range map[string]string{"user.name": cfg.GitName, "user.email": cfg.GitEmail} {
		if v == "" {
			continue
		}
		if _, err := g.run(ctx, cfg.RepoDir, "config", k, v); err != nil {
			return err
		}
	}
	_, _ = fmt.Fprintf(log, "prepared %s from %s\n", cfg.Branch, start)
	return nil
}

// maxOutputChars is how much of a command's output Claude Code shows the agent.
// Longer output becomes a short preview and a file path. It is set with the
// bashOutputMaxChars setting, because BASH_MAX_OUTPUT_LENGTH leaves that preview
// as it is. See docs/decisions.md, "Claude Code headless, on a subscription token".
const maxOutputChars = 80_000

// ClaudeArgs returns the arguments for a headless Claude Code run.
func ClaudeArgs(prompt, model, effort string) []string {
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--dangerously-skip-permissions",
		"--settings", fmt.Sprintf(`{"bashOutputMaxChars":%d}`, maxOutputChars)}
	if model != "" {
		args = append(args, "--model", model)
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	return append(args, prompt)
}

// defaultStopGrace is how long Claude gets to exit after it is told to stop.
const defaultStopGrace = 10 * time.Second

// RunClaude runs Claude Code in the clone with the prompt from promptFile.
// Its stream-json transcript goes to stdout, and so to the pod's logs. At
// cfg.StopAt it stops Claude, records the timeout for finish, and succeeds. With
// cfg.SaveUnfinished it then commits what Claude left uncommitted, and does the
// same at the usage limit.
func RunClaude(ctx context.Context, cfg Config, promptFile, model, effort string, stdout, stderr io.Writer) error {
	prompt, err := os.ReadFile(promptFile)
	if err != nil {
		return fmt.Errorf("read the prompt: %w", err)
	}
	runCtx := ctx
	if !cfg.StopAt.IsZero() {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithDeadline(ctx, cfg.StopAt)
		defer cancel()
	}
	cmd := exec.CommandContext(runCtx, "claude", ClaudeArgs(string(prompt), model, effort)...)
	cmd.Dir = cfg.RepoDir
	watch := &usageWatcher{out: stdout}
	cmd.Stdout, cmd.Stderr = watch, stderr
	timedOut := false
	cmd.Cancel = func() error {
		err := cmd.Process.Signal(syscall.SIGTERM)
		// Not a timeout if Claude had already exited, or if the step itself was
		// told to stop.
		timedOut = err == nil && ctx.Err() == nil
		return err
	}
	// After this, Claude is killed and its output closed, even if a command it
	// started still holds the output open. Such a command ends with the container.
	cmd.WaitDelay = cmp.Or(cfg.StopGrace, defaultStopGrace)
	runErr := cmd.Run()
	watch.Close()
	if errors.Is(runErr, exec.ErrWaitDelay) {
		runErr = nil // Claude itself succeeded; only a command it left behind did not end
	}
	switch {
	case cfg.SaveUnfinished && watch.Status.UsageLimit:
		saveUnfinished(ctx, cfg, &watch.Status, "the Claude usage limit", stderr)
	case cfg.SaveUnfinished && timedOut:
		saveUnfinished(ctx, cfg, &watch.Status, "its time limit", stderr)
	case timedOut:
		checkCtx, cancel := context.WithTimeout(ctx, cmp.Or(cfg.SaveTimeout, saveTimeout))
		defer cancel()
		dirty, err := uncommitted(checkCtx, cfg.RepoDir)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "check for uncommitted changes: %v\n", err)
		}
		watch.Status.Uncommitted = dirty
	case cmd.Process == nil && ctx.Err() == nil && errors.Is(runErr, context.DeadlineExceeded):
		timedOut = true // the time had passed before Claude could start
	}
	watch.Status.TimedOut = timedOut

	// Written here, after Claude has exited, so nothing the agent left at
	// this path counts. A run that hit the usage limit or its time limit
	// succeeds: finish must still run, to report it and to push.
	if cfg.StatusFile != "" {
		b, _ := json.Marshal(watch.Status)
		if err := os.WriteFile(cfg.StatusFile, b, 0o644); err != nil {
			return fmt.Errorf("write the claude status: %w", err)
		}
	}
	if watch.Status.UsageLimit || watch.Status.TimedOut {
		return nil
	}
	return runErr
}

// Finish reads the agent's result, pushes its commits when the lane pushes,
// and prints the Outcome line. A run stopped at its time limit has no result,
// but its commits are pushed all the same, and so are those of a run at the usage
// limit when cfg.SaveUnfinished is set. It returns an error when there is
// no usable result or the push failed; the outcome line is printed either way.
func Finish(ctx context.Context, cfg Config, out io.Writer) error {
	o, err := finish(ctx, cfg)
	if err != nil {
		o.Error = err.Error()
		o.Pushed = false
	}
	_, _ = fmt.Fprintln(out, o.Line())
	return err
}

func finish(ctx context.Context, cfg Config) (agentrun.Outcome, error) {
	st := readStatus(cfg.StatusFile)
	o, err := finishRun(ctx, cfg, st)
	o.Usage = st.Usage // on every path, so metrics see failed and held runs too
	return o, err
}

func finishRun(ctx context.Context, cfg Config, st agentrun.ClaudeStatus) (agentrun.Outcome, error) {
	var o agentrun.Outcome
	switch {
	case st.UsageLimit:
		// On hold, whatever becomes of the push: no result to read.
		o.UsageLimit, o.ResetsAt = true, st.ResetsAt
		if !cfg.SaveUnfinished {
			return o, nil
		}
		o.Uncommitted = st.Uncommitted
	case st.TimedOut:
		// Claude was cut off: any result file is not its last word, so only
		// the commits count.
		o.TimedOut, o.Uncommitted = true, st.Uncommitted
	default:
		token, err := cfg.token()
		if err != nil {
			return o, err
		}
		res, err := readResult(cfg.ResultFile, append([]string{token}, cfg.Secrets...))
		if err != nil {
			return o, err
		}
		o.Result = &res
	}
	if !cfg.Push {
		return o, nil
	}
	saved := ""
	if o.Result == nil {
		saved = st.Saved
	}
	p, err := newPusher(ctx, cfg)
	if err == nil {
		defer p.close()
		err = p.pushAll(ctx, &o, saved)
	}
	if saved != "" && !o.Saved {
		o.Uncommitted = true // what that commit held didn't reach the remote
	}
	if err == nil && o.Result != nil && !o.Pushed {
		o.Ahead, err = p.ahead(ctx)
	}
	return o, err
}

// pusher pushes to cfg.Branch from a bare repository of its own, whose config
// and hooks are ours and not the agent's.
type pusher struct {
	cfg    Config
	token  string
	g      gitRunner
	repo   string
	exists bool   // whether the remote has cfg.Branch
	oldSHA string // the remote's tip: cfg.Branch's, or cfg.Base's if there is none
	newSHA string // the clone's HEAD
}

// newPusher fetches the remote's tip and the clone's HEAD. Call close when done.
func newPusher(ctx context.Context, cfg Config) (*pusher, error) {
	token, err := cfg.token()
	if err != nil {
		return nil, err
	}
	p := &pusher{cfg: cfg, token: token, g: gitRunner{env: gitEnv(token)}}
	if p.repo, err = os.MkdirTemp(mkdirAll(cfg.ScratchDir), "push-*.git"); err != nil {
		return nil, err
	}
	if err := p.fetch(ctx); err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

func (p *pusher) close() { _ = os.RemoveAll(p.repo) }

func (p *pusher) fetch(ctx context.Context) error {
	if _, err := p.g.run(ctx, p.repo, "init", "--quiet", "--bare"); err != nil {
		return err
	}
	// What the remote has now, fetched by us rather than taken from the workspace.
	var err error
	if p.exists, err = p.g.remoteHas(ctx, p.repo, p.cfg.Remote, p.cfg.Branch); err != nil {
		return err
	}
	from := p.cfg.Base
	if p.exists {
		from = p.cfg.Branch
	}
	if p.oldSHA, err = p.get(ctx, p.cfg.Remote, "refs/heads/"+from, "refs/orthanc/old"); err != nil {
		return err
	}
	// The agent's work: only the objects reachable from its HEAD.
	p.newSHA, err = p.get(ctx, "file://"+p.cfg.RepoDir, "HEAD", "refs/orthanc/new")
	return err
}

// get fetches ref from a repository into the ref as, and returns its commit.
func (p *pusher) get(ctx context.Context, from, ref, as string) (string, error) {
	if _, err := p.g.run(ctx, p.repo, "fetch", "--quiet", "--no-tags", from, "+"+ref+":"+as); err != nil {
		return "", err
	}
	return p.g.run(ctx, p.repo, "rev-parse", as)
}

// base returns the tip of the remote's base branch.
func (p *pusher) base(ctx context.Context) (string, error) {
	if !p.exists {
		return p.oldSHA, nil // fetch took it from there
	}
	return p.get(ctx, p.cfg.Remote, "refs/heads/"+p.cfg.Base, "refs/orthanc/base")
}

// pushAll pushes the clone's HEAD and records in o what was pushed. saved is the
// commit the claude step made of a stopped run's changes, or "". If that is on
// top and the push is refused, it tries again without it: a stray file must not
// cost the run the commits it made itself.
func (p *pusher) pushAll(ctx context.Context, o *agentrun.Outcome, saved string) error {
	head, err := p.push(ctx, p.newSHA)
	if saved != "" && saved == p.newSHA {
		if err == nil {
			o.Saved = head == saved
		} else {
			refused := err
			parent, perr := p.g.run(ctx, p.repo, "rev-parse", "--verify", saved+"^1")
			if perr != nil {
				return refused
			}
			if head, err = p.push(ctx, parent); err == nil {
				o.SaveError = refused.Error()
			}
		}
	}
	o.Pushed, o.Head = head != "", head
	return err
}

// ahead reports whether the remote's branch has commits that its base doesn't.
func (p *pusher) ahead(ctx context.Context) (bool, error) {
	if !p.exists {
		return false, nil
	}
	base, err := p.base(ctx)
	if err != nil {
		return false, err
	}
	n, err := p.g.run(ctx, p.repo, "rev-list", "--count", base+".."+p.oldSHA)
	return err == nil && n != "0", err
}

// push checks the commits up to newSHA and pushes them to cfg.Branch. It returns
// newSHA, or "" when there was nothing new to push.
func (p *pusher) push(ctx context.Context, newSHA string) (string, error) {
	g, repo, oldSHA, cfg := p.g, p.repo, p.oldSHA, p.cfg
	if p.exists {
		if oldSHA == newSHA {
			return "", nil // no commits
		}
		// Only history already on the remote branch needs protecting.
		if _, err := g.run(ctx, repo, "merge-base", "--is-ancestor", oldSHA, newSHA); err != nil {
			return "", fmt.Errorf("refusing to rewrite history: %s is not built on %s's tip", short(newSHA), cfg.Branch)
		}
	} else if _, err := g.run(ctx, repo, "merge-base", "--is-ancestor", newSHA, oldSHA); err == nil {
		// First build: there is no remote history to rewrite, and main may have
		// moved since the clone. HEAD already on main's tip means no commits.
		return "", nil
	}
	if err := scanForSecrets(ctx, g, repo, oldSHA, newSHA, append(slices.Clone(cfg.Secrets), p.token)); err != nil {
		return "", err
	}
	// After the scan, because these errors name paths, which could hold a secret.
	if cfg.WriteDir != "" {
		if err := checkWriteDir(ctx, g, repo, oldSHA, newSHA, cfg.WriteDir); err != nil {
			return "", err
		}
	} else {
		base, err := p.base(ctx)
		if err != nil {
			return "", err
		}
		if err := checkClaudeFiles(ctx, g, repo, oldSHA, base, newSHA); err != nil {
			return "", err
		}
	}
	if _, err := g.run(ctx, repo, "push", "--quiet", "--no-verify", cfg.Remote, newSHA+":refs/heads/"+cfg.Branch); err != nil {
		return "", err
	}
	return newSHA, nil
}

// readStatus reads what RunClaude recorded. A missing or unreadable file means
// neither limit was hit, so the run is judged by its result.
func readStatus(path string) agentrun.ClaudeStatus {
	var st agentrun.ClaudeStatus
	if path == "" {
		return st
	}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

// errSecretInResult is fixed text: it goes into a public comment.
var errSecretInResult = errors.New("refusing the result: it contains a secret (one of this run's credentials)")

// readResult reads the agent's result, and refuses one that holds any of
// secrets. It scans the file as written, then what it decodes to, since JSON can
// spell a character as an escape. Both come before Validate, whose error quotes
// the kind.
func readResult(path string, secrets []string) (agentrun.Result, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return agentrun.Result{}, fmt.Errorf("the agent wrote no result: %w", err)
	}
	if containsSecret(string(b), secrets) {
		return agentrun.Result{}, errSecretInResult
	}
	var r agentrun.Result
	if err := json.Unmarshal(b, &r); err != nil {
		return agentrun.Result{}, fmt.Errorf("the agent's result can't be decoded: %w", err)
	}
	decoded := []string{string(r.Kind), r.Body, r.Tier, r.TierReason}
	for _, t := range r.Tickets {
		decoded = append(decoded, t.Title, t.Body, t.Tier, t.TierReason)
	}
	for _, p := range r.Proposals {
		decoded = append(decoded, p.Repo, p.Title, p.Body)
	}
	decoded = append(decoded, r.RemainingChecks...)
	for _, text := range decoded {
		if containsSecret(text, secrets) {
			return agentrun.Result{}, errSecretInResult
		}
	}
	if err := r.Validate(); err != nil {
		return agentrun.Result{}, fmt.Errorf("the agent's result is unusable: %w", err)
	}
	return r, nil
}

func mkdirAll(dir string) string {
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
