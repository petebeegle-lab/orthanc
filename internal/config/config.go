// Package config loads the controller's configuration, a JSON file rendered
// by the Helm chart from its values.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/petebeegle-lab/orthanc/internal/tier"
)

// MinPollInterval keeps polling well inside GitHub's rate limits.
const MinPollInterval = 15 * time.Second

const defaultPollInterval = 45 * time.Second

const (
	defaultMaxConcurrentRuns = 2
	defaultUsageLimitBackoff = 30 * time.Minute
)

// Config is the controller's configuration.
type Config struct {
	AppID             int64
	PrivateKeyPath    string
	PollInterval      time.Duration
	MaxConcurrentRuns int           // agent Jobs active at once, across every board
	UsageLimitBackoff time.Duration // how long a usage-limited run waits when Claude gave no reset time
	Allowlist         []string
	Boards            []Board
	Agent             Agent
	// LogsURL is an optional template for a link to a run's logs, with the
	// tokens {job}, {from} and {to}. It is stored already URL-encoded.
	LogsURL string
	// LiveURL is LogsURL's counterpart for a run that is still working. It has
	// the tokens {job} and {from}, and its own end time, such as "now".
	LiveURL string
	// LabContext is the owner/name of the repo whose files every run is given;
	// empty turns it off.
	LabContext string
	Retro      Retro
	// Tiers is what each build tier runs on, with the defaults filled in.
	Tiers tier.Settings
}

// Retro is the retro on a finished card's runs. It needs their transcripts,
// which are kept while it is on, and LabContext, where it writes.
type Retro struct {
	Enabled bool
}

type retroFile struct {
	Enabled bool `json:"enabled"`
}

// Agent is how agent Jobs run.
type Agent struct {
	Namespace         string // where Jobs are created; the controller's own namespace
	Image             string
	ClaudeTokenSecret string // Secret with the Claude OAuth token
	ClaudeTokenKey    string // its key; default "token"
	Resources         corev1.ResourceRequirements
	Affinity          *corev1.Affinity // which nodes runs may use; nil leaves it to the scheduler
}

type agentFile struct {
	Namespace         string           `json:"namespace"`
	Image             string           `json:"image"`
	ClaudeTokenSecret string           `json:"claudeTokenSecret"`
	ClaudeTokenKey    string           `json:"claudeTokenKey"`
	CPU               string           `json:"cpu"`
	Memory            string           `json:"memory"`
	Affinity          *corev1.Affinity `json:"affinity"`
}

// Board is one Projects board and the repositories whose issues it holds.
// For now a board holds exactly one repository (docs/decisions.md, "One
// repository per board").
type Board struct {
	Owner   string   `json:"owner"`
	Project int      `json:"project"`
	Repos   []string `json:"repos"`
}

type file struct {
	AppID             int64                   `json:"appID"`
	PrivateKeyPath    string                  `json:"privateKeyPath"`
	PollInterval      string                  `json:"pollInterval"`
	MaxConcurrentRuns *int                    `json:"maxConcurrentRuns"`
	UsageLimitBackoff string                  `json:"usageLimitBackoff"`
	Allowlist         []string                `json:"allowlist"`
	Boards            []Board                 `json:"boards"`
	Agent             agentFile               `json:"agent"`
	LogsURL           string                  `json:"logsURL"`
	LiveURL           string                  `json:"liveURL"`
	LabContext        string                  `json:"labContext"`
	Retro             retroFile               `json:"retro"`
	Tiers             map[string]tier.Setting `json:"tiers"`
}

// Load reads and validates the config file at path.
func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer func() { _ = f.Close() }()
	c, err := Parse(f)
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Parse reads and validates a config document. Unknown fields are errors, so
// a misspelt value fails loudly instead of being ignored.
func Parse(r io.Reader) (Config, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var f file
	if err := dec.Decode(&f); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}

	c := Config{
		AppID:             f.AppID,
		PrivateKeyPath:    f.PrivateKeyPath,
		PollInterval:      defaultPollInterval,
		MaxConcurrentRuns: defaultMaxConcurrentRuns,
		UsageLimitBackoff: defaultUsageLimitBackoff,
		Allowlist:         f.Allowlist,
		Boards:            f.Boards,
		LogsURL:           f.LogsURL,
		LiveURL:           f.LiveURL,
		LabContext:        f.LabContext,
		Retro:             Retro(f.Retro),
	}
	var errs []error
	if f.PollInterval != "" {
		d, err := time.ParseDuration(f.PollInterval)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("pollInterval: %w", err))
		case d < MinPollInterval:
			errs = append(errs, fmt.Errorf("pollInterval %v is below the minimum %v", d, MinPollInterval))
		default:
			c.PollInterval = d
		}
	}
	if f.MaxConcurrentRuns != nil {
		if *f.MaxConcurrentRuns < 1 {
			errs = append(errs, fmt.Errorf("maxConcurrentRuns %d must be at least 1", *f.MaxConcurrentRuns))
		} else {
			c.MaxConcurrentRuns = *f.MaxConcurrentRuns
		}
	}
	if f.UsageLimitBackoff != "" {
		d, err := time.ParseDuration(f.UsageLimitBackoff)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("usageLimitBackoff: %w", err))
		case d <= 0:
			errs = append(errs, fmt.Errorf("usageLimitBackoff %v must be positive", d))
		default:
			c.UsageLimitBackoff = d
		}
	}
	if c.AppID <= 0 {
		errs = append(errs, errors.New("appID is required"))
	}
	if c.PrivateKeyPath == "" {
		errs = append(errs, errors.New("privateKeyPath is required"))
	}
	if len(c.Allowlist) == 0 {
		errs = append(errs, errors.New("allowlist must name at least one GitHub user"))
	}
	if len(c.Boards) == 0 {
		errs = append(errs, errors.New("boards must list at least one board"))
	}
	for i, b := range c.Boards {
		if b.Owner == "" {
			errs = append(errs, fmt.Errorf("boards[%d]: owner is required", i))
		}
		if b.Project <= 0 {
			errs = append(errs, fmt.Errorf("boards[%d]: project number is required", i))
		}
		if len(b.Repos) != 1 {
			errs = append(errs, fmt.Errorf("boards[%d]: a board holds exactly one repo for now, got %d", i, len(b.Repos)))
		}
		for _, r := range b.Repos {
			if r == "" || strings.Contains(r, "/") {
				errs = append(errs, fmt.Errorf("boards[%d]: %q must be a bare repo name in %s", i, r, b.Owner))
			}
		}
	}
	errs = append(errs, checkLink("logsURL", f.LogsURL), checkLink("liveURL", f.LiveURL))
	if strings.Contains(f.LiveURL, "{to}") {
		errs = append(errs, errors.New(`liveURL must not contain {to}: write its end time in the template, such as "now"`))
	}
	if v := f.LabContext; v != "" {
		owner, name, ok := strings.Cut(v, "/")
		if !ok || owner == "" || name == "" || strings.ContainsAny(v, " \t") || strings.Count(v, "/") != 1 {
			errs = append(errs, fmt.Errorf("labContext %q must be owner/name", v))
		}
	}
	if f.Retro.Enabled && f.LabContext == "" {
		errs = append(errs, errors.New("retro.enabled needs labContext: a retro opens its pull request there"))
	}
	tiers, err := tier.Merge(f.Tiers)
	c.Tiers = tiers
	errs = append(errs, err)
	agent, agentErrs := parseAgent(f.Agent)
	c.Agent = agent
	errs = append(errs, agentErrs...)
	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return c, nil
}

// checkLink checks the template for a link to a run's logs, when it is set.
func checkLink(key, u string) error {
	switch {
	case u == "":
		return nil
	case !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://"):
		return fmt.Errorf("%s must start with http:// or https://", key)
	case !strings.Contains(u, "{job}"):
		return fmt.Errorf("%s must contain {job}", key)
	}
	return nil
}

// parseAgent validates the agent settings. CPU and memory default to 2 CPUs
// and 4Gi; the memory request equals the limit so a run is never evicted for
// memory it was promised.
func parseAgent(a agentFile) (Agent, []error) {
	out := Agent{Namespace: a.Namespace, Image: a.Image, ClaudeTokenSecret: a.ClaudeTokenSecret, ClaudeTokenKey: a.ClaudeTokenKey}
	if out.ClaudeTokenKey == "" {
		out.ClaudeTokenKey = "token"
	}
	// The chart renders an unset affinity as {}.
	if a.Affinity != nil && *a.Affinity != (corev1.Affinity{}) {
		out.Affinity = a.Affinity
	}
	var errs []error
	for name, v := range map[string]string{"agent.namespace": a.Namespace, "agent.image": a.Image, "agent.claudeTokenSecret": a.ClaudeTokenSecret} {
		if v == "" {
			errs = append(errs, fmt.Errorf("%s is required", name))
		}
	}
	cpu, mem := a.CPU, a.Memory
	if cpu == "" {
		cpu = "2"
	}
	if mem == "" {
		mem = "4Gi"
	}
	cpuQ, err := resource.ParseQuantity(cpu)
	if err != nil {
		errs = append(errs, fmt.Errorf("agent.cpu %q: %w", cpu, err))
	}
	memQ, err := resource.ParseQuantity(mem)
	if err != nil {
		errs = append(errs, fmt.Errorf("agent.memory %q: %w", mem, err))
	}
	out.Resources = corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m"), corev1.ResourceMemory: memQ},
		Limits:   corev1.ResourceList{corev1.ResourceCPU: cpuQ, corev1.ResourceMemory: memQ},
	}
	return out, errs
}
