// Package cli parses orthanc's command line and dispatches subcommands.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/controller"
	"github.com/petebeegle-lab/orthanc/internal/engine"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/labcontext"
	"github.com/petebeegle-lab/orthanc/internal/metrics"
	"github.com/petebeegle-lab/orthanc/internal/repoconfig"
	"github.com/petebeegle-lab/orthanc/internal/runner"
	"github.com/petebeegle-lab/orthanc/internal/setup"
	"github.com/petebeegle-lab/orthanc/internal/trust"
	"github.com/petebeegle-lab/orthanc/internal/version"
)

const usage = `Usage: orthanc <command> [flags]

Commands:
  run       Run the controller: orthanc run --config <file>
  setup     Prepare a board: orthanc setup --repo <owner/name> [--project <n>]
  version   Print the build version.
  help      Print this help.

setup authenticates with GITHUB_TOKEN if it is set, otherwise as the GitHub
App named by ORTHANC_APP_ID and ORTHANC_PRIVATE_KEY_PATH.
`

// errUsage marks errors that are the caller's fault: exit code 2.
var errUsage = errors.New("usage")

// Run executes the command named by args and returns the process exit code:
// 0 on success, 1 on failure, 2 for a usage error. getenv reads the
// environment.
func Run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "version":
		_, _ = fmt.Fprintln(stdout, version.Version)
		return 0
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, usage)
		return 0
	case "run":
		err = runCmd(ctx, args[1:], stderr)
	case "setup":
		err = setupCmd(ctx, args[1:], getenv, stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "orthanc: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errUsage):
		_, _ = fmt.Fprintf(stderr, "orthanc %s: %v\n", args[0], err)
		return 2
	default:
		_, _ = fmt.Fprintf(stderr, "orthanc %s: %v\n", args[0], err)
		return 1
	}
}

func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

func parse(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected argument %q", errUsage, fs.Arg(0))
	}
	return nil
}

func runCmd(ctx context.Context, args []string, stderr io.Writer) error {
	fs := newFlags("run", stderr)
	path := fs.String("config", "", "path to the controller's JSON config")
	level := fs.String("log-level", "info", "debug, info, warn or error")
	metricsAddr := fs.String("metrics-addr", ":9090", "address that serves /metrics and /healthz; empty turns them off")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *path == "" {
		return fmt.Errorf("%w: --config is required", errUsage)
	}
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(*level)); err != nil {
		return fmt.Errorf("%w: --log-level: %w", errUsage, err)
	}
	log := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: lvl}))

	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	key, err := os.ReadFile(cfg.PrivateKeyPath)
	if err != nil {
		return fmt.Errorf("read the App private key: %w", err)
	}
	kubeCfg, err := kubeConfig()
	if err != nil {
		return err
	}
	kube, err := kubernetes.NewForConfig(kubeCfg)
	if err != nil {
		return err
	}
	meta, err := metadata.NewForConfig(kubeCfg)
	if err != nil {
		return err
	}
	recorder := metrics.NewRecorder()
	accounts := ownerClients{}
	for _, b := range cfg.Boards {
		if _, ok := accounts[b.Owner]; ok {
			continue
		}
		c, err := gh.NewAppClient(ctx, gh.AppAuth{AppID: cfg.AppID, PrivateKey: key, Owner: b.Owner})
		if err != nil {
			return err
		}
		bot, err := c.BotIdentity(ctx)
		if err != nil {
			return err
		}
		accounts[b.Owner] = account{client: c, bot: bot}
		log.Info("acting as", "owner", b.Owner, "bot", bot.Login)
	}

	if *metricsAddr != "" {
		ln, err := net.Listen("tcp", *metricsAddr)
		if err != nil {
			return fmt.Errorf("listen for metrics: %w", err)
		}
		log.Info("serving metrics", "addr", ln.Addr().String())
		go func() {
			if err := serveMetrics(ctx, ln, metricsHandler(recorder.Registry)); err != nil {
				log.Error("metrics server", "err", err)
			}
		}()
	}

	log.Info("starting", "version", version.Version, "boards", len(cfg.Boards), "poll_interval", cfg.PollInterval.String())
	c := newController(cfg, accounts, kube, meta, recorder, log)
	if err := c.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	log.Info("stopped")
	return nil
}

// newController builds the controller, and an engine for each owner, from the
// config. It makes no calls. Everything the config sets, apart from signing in,
// is wired here, where TestEverySettingReachesTheController can see it.
func newController(cfg config.Config, accounts ownerClients, kube kubernetes.Interface,
	meta metadata.Interface, recorder *metrics.Recorder, log *slog.Logger) *controller.Controller {
	var transcripts engine.Transcripts // stays nil, which is off, unless enabled
	if cfg.Retro.Enabled {
		transcripts = &runner.Transcripts{Kube: kube, Meta: meta, Logs: runner.KubeLogs{Kube: kube}, Namespace: cfg.Agent.Namespace}
	}
	engines := make(map[string]*engine.Engine, len(accounts))
	for owner, a := range accounts {
		e := &engine.Engine{
			GitHub: a.client,
			Runs: &runner.Launcher{Kube: kube, Tokens: a.client, Logs: runner.KubeLogs{Kube: kube}, Opts: runner.Options{
				Namespace:         cfg.Agent.Namespace,
				Image:             cfg.Agent.Image,
				ClaudeTokenSecret: cfg.Agent.ClaudeTokenSecret,
				ClaudeTokenKey:    cfg.Agent.ClaudeTokenKey,
				Resources:         cfg.Agent.Resources,
				Affinity:          cfg.Agent.Affinity,
				GitName:           a.bot.Login,
				GitEmail:          a.bot.Email,
			}},
			Transcripts: transcripts,
			RetroRepo:   cfg.LabContext,
			CPUs:        float64(cfg.Agent.Resources.Limits.Cpu().MilliValue()) / 1000,
			Tiers:       cfg.Tiers,
			Limit:       cfg.MaxConcurrentRuns,
			Backoff:     cfg.UsageLimitBackoff,
			Trust:       trust.New(cfg.Allowlist),
			Self:        a.bot.Login,
			Log:         log,
			LogsURL:     cfg.LogsURL,
			LiveURL:     cfg.LiveURL,
			Namespace:   cfg.Agent.Namespace,
			Metrics:     recorder,
			Repos:       repoconfig.NewLoader(a.client),
		}
		if cfg.LabContext != "" {
			e.Lab = labcontext.NewLoader(a.client, cfg.LabContext)
		}
		engines[owner] = e
	}
	return &controller.Controller{
		Boards:   cfg.Boards,
		GitHub:   accounts,
		Trust:    trust.New(cfg.Allowlist),
		Observer: observer{summary: controller.LogObserver{Log: log}, engines: engines},
		Log:      log,
		Interval: cfg.PollInterval,
	}
}

// observer logs each poll, then hands the board to its owner's engine. It is a
// struct, not a controller.ObserverFunc, so that a test can compare two
// controllers: reflect.DeepEqual never finds two funcs equal.
type observer struct {
	summary controller.LogObserver
	engines map[string]*engine.Engine
}

func (o observer) Observe(ctx context.Context, b config.Board, board gh.Board, views []controller.View) {
	o.summary.Observe(ctx, b, board, views)
	o.engines[b.Owner].Observe(ctx, b, board, views)
}

// kubeConfig connects in-cluster, or through KUBECONFIG when run elsewhere.
func kubeConfig() (*rest.Config, error) {
	rc, err := rest.InClusterConfig()
	if err != nil {
		rules := clientcmd.NewDefaultClientConfigLoadingRules()
		rc, err = clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{}).ClientConfig()
		if err != nil {
			return nil, fmt.Errorf("no Kubernetes config (not in a cluster, and KUBECONFIG gave none): %w", err)
		}
	}
	return rc, nil
}

// ownerClients routes each call to the App installation of the owner it
// concerns, since an App has one installation per organization.
type ownerClients map[string]account

// account is orthanc's App as installed for one owner: a client signed in to
// that installation, and the bot user it acts as.
type account struct {
	client *gh.Client
	bot    gh.Identity
}

func (o ownerClients) ReadBoard(ctx context.Context, owner string, number int) (gh.Board, error) {
	c, err := o.client(owner)
	if err != nil {
		return gh.Board{}, err
	}
	return c.ReadBoard(ctx, owner, number)
}

func (o ownerClients) client(owner string) (*gh.Client, error) {
	a, ok := o[owner]
	if !ok {
		return nil, fmt.Errorf("no App installation for %s", owner)
	}
	return a.client, nil
}

func setupCmd(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	fs := newFlags("setup", stderr)
	repoFlag := fs.String("repo", "", "the repository, as owner/name")
	project := fs.Int("project", 0, "the board's number; omit to create a board")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *repoFlag == "" {
		return fmt.Errorf("%w: --repo is required", errUsage)
	}
	owner, repo, ok := strings.Cut(*repoFlag, "/")
	if !ok || owner == "" || repo == "" || strings.Contains(repo, "/") {
		return fmt.Errorf("%w: --repo must be owner/name, got %q", errUsage, *repoFlag)
	}

	client, err := setupClient(ctx, getenv, owner)
	if err != nil {
		return err
	}
	res, err := setup.Run(ctx, client, owner, repo, *project)
	if err != nil {
		return err
	}

	w := func(format string, a ...any) { _, _ = fmt.Fprintf(stdout, format+"\n", a...) }
	if res.Created {
		w("Created board %s#%d for %s/%s.", owner, res.Project, owner, repo)
	} else {
		w("Board %s#%d.", owner, res.Project)
	}
	if len(res.AddedLanes) > 0 {
		names := make([]string, len(res.AddedLanes))
		for i, l := range res.AddedLanes {
			names[i] = string(l)
		}
		w("Added Status options: %s.", strings.Join(names, ", "))
	}
	if len(res.Extras) > 0 {
		w("Left alone (not lanes): %s.", strings.Join(res.Extras, ", "))
	}
	if !res.Created && len(res.AddedLanes) == 0 {
		w("Already set up; nothing changed.")
	}
	w("Put this board in the Helm values: {owner: %s, project: %d, repos: [%s]}.", owner, res.Project, repo)
	return nil
}

func setupClient(ctx context.Context, getenv func(string) string, owner string) (*gh.Client, error) {
	base := getenv("ORTHANC_GITHUB_API_URL") // tests only; defaults to github.com
	if tok := getenv("GITHUB_TOKEN"); tok != "" {
		return gh.NewTokenClient(tok, base), nil
	}
	idText, keyPath := getenv("ORTHANC_APP_ID"), getenv("ORTHANC_PRIVATE_KEY_PATH")
	if idText == "" {
		return nil, errors.New("no credentials: set GITHUB_TOKEN, or ORTHANC_APP_ID and ORTHANC_PRIVATE_KEY_PATH")
	}
	if keyPath == "" {
		return nil, errors.New("ORTHANC_APP_ID is set but ORTHANC_PRIVATE_KEY_PATH is not")
	}
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id <= 0 {
		return nil, fmt.Errorf("ORTHANC_APP_ID must be a number, got %q", idText)
	}
	key, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("read the App private key: %w", err)
	}
	return gh.NewAppClient(ctx, gh.AppAuth{AppID: id, PrivateKey: key, Owner: owner, BaseURL: base})
}

// metricsHandler serves /metrics from reg, and /healthz.
func metricsHandler(reg *metrics.Registry) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/metrics", reg.Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	return mux
}

// serveMetrics serves h on ln until ctx ends, then shuts down. It returns nil
// after a clean shutdown.
func serveMetrics(ctx context.Context, ln net.Listener, h http.Handler) error {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		<-done
		return nil
	}
	return err
}
