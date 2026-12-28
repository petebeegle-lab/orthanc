package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/tier"
)

const valid = `{
  "appID": 12345,
  "privateKeyPath": "/var/run/orthanc/app-key.pem",
  "pollInterval": "45s",
  "allowlist": ["petebeegle"],
  "boards": [{"owner": "petebeegle-lab", "project": 1, "repos": ["orthanc"]}],
  "agent": {
    "namespace": "orthanc",
    "image": "ghcr.io/petebeegle-lab/orthanc-agent:0.1.0",
    "claudeTokenSecret": "orthanc-claude-token",
    "cpu": "2",
    "memory": "4Gi"
  }
}`

func TestParseValid(t *testing.T) {
	c, err := config.Parse(strings.NewReader(valid))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if c.AppID != 12345 || c.PrivateKeyPath != "/var/run/orthanc/app-key.pem" {
		t.Errorf("app = %d %q", c.AppID, c.PrivateKeyPath)
	}
	if c.PollInterval != 45*time.Second {
		t.Errorf("PollInterval = %v, want 45s", c.PollInterval)
	}
	if len(c.Boards) != 1 || c.Boards[0].Owner != "petebeegle-lab" || c.Boards[0].Project != 1 || c.Boards[0].Repos[0] != "orthanc" {
		t.Errorf("Boards = %+v", c.Boards)
	}
	a := c.Agent
	if a.Namespace != "orthanc" || a.Image != "ghcr.io/petebeegle-lab/orthanc-agent:0.1.0" || a.ClaudeTokenSecret != "orthanc-claude-token" || a.ClaudeTokenKey != "token" {
		t.Errorf("Agent = %+v", a)
	}
	if a.Resources.Limits.Cpu().String() != "2" || a.Resources.Limits.Memory().String() != "4Gi" {
		t.Errorf("Agent limits = %v", a.Resources.Limits)
	}
	if a.Resources.Requests.Memory().String() != "4Gi" {
		t.Errorf("Agent memory request = %v, want it equal to the limit", a.Resources.Requests.Memory())
	}
}

func TestTiersAreMergedWithTheDefaults(t *testing.T) {
	with := func(tiers string) (config.Config, error) {
		return config.Parse(strings.NewReader(strings.Replace(valid, `"appID"`, `"tiers": `+tiers+`, "appID"`, 1)))
	}
	c, err := with(`{}`)
	if err != nil || len(c.Tiers) != 4 || c.Tiers["small"] != (tier.Setting{Model: "claude-sonnet-5-6", Effort: "medium"}) {
		t.Errorf("defaults = %+v, %v", c.Tiers, err)
	}
	c, err = with(`{"small": {"model": "claude-opus-5-6", "effort": "low"}, "hard": {"effort": "max"}}`)
	if err != nil || c.Tiers["small"] != (tier.Setting{Model: "claude-opus-5-6", Effort: "low"}) ||
		c.Tiers["hard"] != (tier.Setting{Model: "claude-opus-5-6", Effort: "max"}) {
		t.Errorf("tiers = %+v, %v", c.Tiers, err)
	}
	for in, want := range map[string]string{
		`{"tiny": {"model": "opus"}}`:   "tiers.tiny",
		`{"small": {"effort": "huge"}}`: "tiers.small.effort",
		`{"small": {"model": "a b"}}`:   "tiers.small.model",
		`{"small": {"modle": "opus"}}`:  "modle",
	} {
		if _, err := with(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want it to name %s", in, err, want)
		}
	}
}

func TestAgentResourcesDefault(t *testing.T) {
	in := strings.Replace(valid, `,
    "cpu": "2",
    "memory": "4Gi"`, "", 1)
	c, err := config.Parse(strings.NewReader(in))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if c.Agent.Resources.Limits.Cpu().String() != "2" || c.Agent.Resources.Limits.Memory().String() != "4Gi" {
		t.Errorf("default limits = %v", c.Agent.Resources.Limits)
	}
}

func TestAgentAffinityIsRead(t *testing.T) {
	in := strings.Replace(valid, `"cpu": "2",`, `"cpu": "2",
    "affinity": {"nodeAffinity": {"requiredDuringSchedulingIgnoredDuringExecution": {"nodeSelectorTerms": [
      {"matchExpressions": [{"key": "kubernetes.io/hostname", "operator": "NotIn", "values": ["slow"]}]}]}}},`, 1)
	c, err := config.Parse(strings.NewReader(in))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	a := c.Agent.Affinity
	if a == nil || a.NodeAffinity == nil || a.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution == nil {
		t.Fatalf("Affinity = %+v, want the configured node affinity", a)
	}
	got := a.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[0].MatchExpressions[0]
	if got.Key != "kubernetes.io/hostname" || got.Operator != "NotIn" || len(got.Values) != 1 || got.Values[0] != "slow" {
		t.Errorf("expression = %+v", got)
	}
}

func TestAnEmptyAgentAffinityIsNone(t *testing.T) {
	for name, in := range map[string]string{
		"missing": valid,
		"empty":   strings.Replace(valid, `"cpu": "2",`, `"cpu": "2", "affinity": {},`, 1),
	} {
		c, err := config.Parse(strings.NewReader(in))
		if err != nil {
			t.Fatalf("%s: Parse: %v", name, err)
		}
		if c.Agent.Affinity != nil {
			t.Errorf("%s: Affinity = %+v, want nil", name, c.Agent.Affinity)
		}
	}
}

func TestPollIntervalDefaultsTo45s(t *testing.T) {
	c, err := config.Parse(strings.NewReader(strings.Replace(valid, `"pollInterval": "45s",`, "", 1)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if c.PollInterval != 45*time.Second {
		t.Errorf("PollInterval = %v, want 45s", c.PollInterval)
	}
}

func TestParseRejects(t *testing.T) {
	cases := map[string]struct{ old, new, wantErr string }{
		"no app id":          {`"appID": 12345`, `"appID": 0`, "appID"},
		"no key path":        {`"privateKeyPath": "/var/run/orthanc/app-key.pem"`, `"privateKeyPath": ""`, "privateKeyPath"},
		"empty allowlist":    {`["petebeegle"]`, `[]`, "allowlist"},
		"no boards":          {`[{"owner": "petebeegle-lab", "project": 1, "repos": ["orthanc"]}]`, `[]`, "boards"},
		"two repos on board": {`"repos": ["orthanc"]`, `"repos": ["orthanc", "other"]`, "one repo"},
		"no repo on board":   {`"repos": ["orthanc"]`, `"repos": []`, "one repo"},
		"no project number":  {`"project": 1`, `"project": 0`, "project"},
		"no owner":           {`"owner": "petebeegle-lab"`, `"owner": ""`, "owner"},
		"poll too fast":      {`"45s"`, `"5s"`, "pollInterval"},
		"bad duration":       {`"45s"`, `"soon"`, "pollInterval"},
		"misspelt field":     {`"pollInterval": "45s"`, `"pollIntervall": "45s"`, "pollIntervall"},
		"repo with owner":    {`"repos": ["orthanc"]`, `"repos": ["petebeegle-lab/orthanc"]`, "repo name"},
		"no agent namespace": {`"namespace": "orthanc"`, `"namespace": ""`, "agent.namespace"},
		"no agent image":     {`"image": "ghcr.io/petebeegle-lab/orthanc-agent:0.1.0"`, `"image": ""`, "agent.image"},
		"no claude secret":   {`"claudeTokenSecret": "orthanc-claude-token"`, `"claudeTokenSecret": ""`, "agent.claudeTokenSecret"},
		"bad cpu":            {`"cpu": "2"`, `"cpu": "lots"`, "agent.cpu"},
		"misspelt affinity":  {`"cpu": "2"`, `"cpu": "2", "affinity": {"nodeAfinity": {}}`, "nodeAfinity"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			in := strings.Replace(valid, tc.old, tc.new, 1)
			if in == valid {
				t.Fatalf("test case did not change the input")
			}
			_, err := config.Parse(strings.NewReader(in))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("Parse error = %v, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

func TestRunLimitsDefault(t *testing.T) {
	c, err := config.Parse(strings.NewReader(valid))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if c.MaxConcurrentRuns != 2 || c.UsageLimitBackoff != 30*time.Minute {
		t.Errorf("MaxConcurrentRuns = %d, UsageLimitBackoff = %v; want 2 and 30m", c.MaxConcurrentRuns, c.UsageLimitBackoff)
	}
}

func TestRunLimitsAreRead(t *testing.T) {
	in := strings.Replace(valid, `"pollInterval": "45s",`, `"pollInterval": "45s", "maxConcurrentRuns": 5, "usageLimitBackoff": "1h",`, 1)
	c, err := config.Parse(strings.NewReader(in))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if c.MaxConcurrentRuns != 5 || c.UsageLimitBackoff != time.Hour {
		t.Errorf("MaxConcurrentRuns = %d, UsageLimitBackoff = %v", c.MaxConcurrentRuns, c.UsageLimitBackoff)
	}
}

func TestRunLimitsRejects(t *testing.T) {
	for name, tc := range map[string]struct{ add, wantErr string }{
		"zero runs":     {`"maxConcurrentRuns": 0,`, "maxConcurrentRuns"},
		"negative runs": {`"maxConcurrentRuns": -1,`, "maxConcurrentRuns"},
		"bad backoff":   {`"usageLimitBackoff": "later",`, "usageLimitBackoff"},
		"zero backoff":  {`"usageLimitBackoff": "0s",`, "usageLimitBackoff"},
	} {
		t.Run(name, func(t *testing.T) {
			in := strings.Replace(valid, `"pollInterval": "45s",`, `"pollInterval": "45s", `+tc.add, 1)
			_, err := config.Parse(strings.NewReader(in))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("Parse error = %v, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

func TestLogsURLIsOptional(t *testing.T) {
	c, err := config.Parse(strings.NewReader(valid))
	if err != nil || c.LogsURL != "" {
		t.Fatalf("Parse = %q, %v", c.LogsURL, err)
	}
}

func TestLogsURLKeepsTheTemplateAsWritten(t *testing.T) {
	const tmpl = "https://grafana.example.com/explore?panes=%7B%22expr%22:%22%7Bpod=~%5C%22{job}-.*%5C%22%7D%22,%22from%22:%22{from}%22,%22to%22:%22{to}%22%7D"
	in := strings.Replace(valid, `"pollInterval"`, `"logsURL": "`+strings.ReplaceAll(tmpl, `\`, `\\`)+`", "pollInterval"`, 1)
	c, err := config.Parse(strings.NewReader(in))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if c.LogsURL != tmpl {
		t.Errorf("LogsURL = %q, want it unchanged", c.LogsURL)
	}
}

func TestLogsURLRejects(t *testing.T) {
	cases := map[string]string{
		"no scheme":  "grafana.example.com/explore?pod={job}",
		"bad scheme": "ftp://grafana.example.com/{job}",
		"no {job}":   "https://grafana.example.com/explore?from={from}",
	}
	for name, u := range cases {
		t.Run(name, func(t *testing.T) {
			in := strings.Replace(valid, `"pollInterval"`, `"logsURL": "`+u+`", "pollInterval"`, 1)
			_, err := config.Parse(strings.NewReader(in))
			if err == nil || !strings.Contains(err.Error(), "logsURL") {
				t.Errorf("Parse error = %v, want it to mention logsURL", err)
			}
		})
	}
}

func withLiveURL(u string) string {
	return strings.Replace(valid, `"pollInterval"`, `"liveURL": "`+strings.ReplaceAll(u, `\`, `\\`)+`", "pollInterval"`, 1)
}

func TestLiveURLIsOptionalAndKeptAsWritten(t *testing.T) {
	if c, err := config.Parse(strings.NewReader(valid)); err != nil || c.LiveURL != "" {
		t.Fatalf("without liveURL: Parse = %q, %v", c.LiveURL, err)
	}
	const tmpl = "https://grafana.example.com/explore?panes=%7B%22expr%22:%22%7Bpod=~%5C%22{job}-.*%5C%22%7D%22,%22from%22:%22{from}%22,%22to%22:%22now%22%7D"
	c, err := config.Parse(strings.NewReader(withLiveURL(tmpl)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if c.LiveURL != tmpl {
		t.Errorf("LiveURL = %q, want it unchanged", c.LiveURL)
	}
}

func TestLiveURLRejects(t *testing.T) {
	cases := map[string]string{
		"no scheme":         "grafana.example.com/explore?pod={job}",
		"bad scheme":        "ftp://grafana.example.com/{job}",
		"no {job}":          "https://grafana.example.com/explore?from={from}",
		"a copy of logsURL": "https://grafana.example.com/explore?pod={job}&from={from}&to={to}",
	}
	for name, u := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := config.Parse(strings.NewReader(withLiveURL(u)))
			if err == nil || !strings.Contains(err.Error(), "liveURL must") {
				t.Errorf("Parse error = %v, want it to say what liveURL must be", err)
			}
		})
	}
}

func TestLabContext(t *testing.T) {
	with := func(v string) string {
		return strings.Replace(valid, `"pollInterval"`, `"labContext": "`+v+`", "pollInterval"`, 1)
	}
	if c, err := config.Parse(strings.NewReader(valid)); err != nil || c.LabContext != "" {
		t.Errorf("default: %q, %v", c.LabContext, err)
	}
	if c, err := config.Parse(strings.NewReader(with("petebeegle-lab/context"))); err != nil || c.LabContext != "petebeegle-lab/context" {
		t.Errorf("set: %q, %v", c.LabContext, err)
	}
	for _, bad := range []string{"context", "a/b/c", "/b", "a/", "a b/c"} {
		if _, err := config.Parse(strings.NewReader(with(bad))); err == nil || !strings.Contains(err.Error(), "labContext") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}

func TestTheRetroNeedsTheLabContext(t *testing.T) {
	with := func(keys string) string { return strings.Replace(valid, `"pollInterval"`, keys+`, "pollInterval"`, 1) }
	if _, err := config.Parse(strings.NewReader(with(`"retro": {"enabled": true}`))); err == nil || !strings.Contains(err.Error(), "retro.enabled needs labContext") {
		t.Errorf("without labContext: err = %v", err)
	}
	for _, keys := range []string{`"retro": {"enabled": false}`, `"labContext": "petebeegle-lab/context", "retro": {"enabled": true}`} {
		if _, err := config.Parse(strings.NewReader(with(keys))); err != nil {
			t.Errorf("%s: %v", keys, err)
		}
	}
}
