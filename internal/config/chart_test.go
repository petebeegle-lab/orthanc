package config_test

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/tier"
)

// requireHelm fails the test when helm is missing. A skip would let `go test`
// report ok with the chart untested.
func requireHelm(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Fatal("helm is not installed; the chart tests need it (make check)")
	}
}

// TestTheChartTestsFailWithoutHelm runs a chart test again in a process whose
// PATH has no helm.
func TestTheChartTestsFailWithoutHelm(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestTheChartRendersAConfigTheControllerAccepts$", "-test.v")
	cmd.Env = append(os.Environ(), "PATH="+t.TempDir())
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || !strings.Contains(string(out), "helm is not installed") {
		t.Errorf("without helm the chart test must fail and name helm: err = %v\n%s", err, out)
	}
}

// TestTheChartRendersAConfigTheControllerAccepts renders the Helm chart and
// parses its config.json, so the chart and the controller can't drift apart.
func TestTheChartRendersAConfigTheControllerAccepts(t *testing.T) {
	requireHelm(t)
	cmd := exec.Command("helm", "template", "orthanc", "../../charts/orthanc",
		"--namespace", "orthanc", "--values", "../../charts/orthanc/ci/test-values.yaml",
		"--show-only", "templates/configmap.yaml")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, stderr.String())
	}
	var cm struct {
		Data map[string]string `json:"data"`
	}
	if err := yaml.Unmarshal(out, &cm); err != nil {
		t.Fatalf("decode the ConfigMap: %v", err)
	}
	c, err := config.Parse(strings.NewReader(cm.Data["config.json"]))
	if err != nil {
		t.Fatalf("the controller rejects the chart's config: %v\n%s", err, cm.Data["config.json"])
	}
	if c.AppID != 6303226 || c.Agent.Namespace != "orthanc" || c.Boards[0].Repos[0] != "orthanc" {
		t.Errorf("config = %+v", c)
	}
}

// TestTheChartMountsTheAppKeyReadableByTheController guards a bug found in
// development: the controller runs as a non-root user, so the App key file
// must be group-readable and owned through fsGroup.
func TestTheChartMountsTheAppKeyReadableByTheController(t *testing.T) {
	requireHelm(t)
	out, err := exec.Command("helm", "template", "orthanc", "../../charts/orthanc",
		"--namespace", "orthanc", "--values", "../../charts/orthanc/ci/test-values.yaml",
		"--show-only", "templates/deployment.yaml").Output()
	if err != nil {
		t.Fatalf("helm template: %v", err)
	}
	var d struct {
		Spec struct {
			Template struct {
				Spec struct {
					SecurityContext struct {
						RunAsUser int64  `json:"runAsUser"`
						FSGroup   *int64 `json:"fsGroup"`
					} `json:"securityContext"`
					Volumes []struct {
						Name   string `json:"name"`
						Secret *struct {
							DefaultMode int32 `json:"defaultMode"`
						} `json:"secret"`
					} `json:"volumes"`
				} `json:"spec"`
			} `json:"template"`
		} `json:"spec"`
	}
	if err := yaml.Unmarshal(out, &d); err != nil {
		t.Fatal(err)
	}
	pod := d.Spec.Template.Spec
	if pod.SecurityContext.FSGroup == nil || *pod.SecurityContext.FSGroup != pod.SecurityContext.RunAsUser {
		t.Errorf("fsGroup = %v, want %d", pod.SecurityContext.FSGroup, pod.SecurityContext.RunAsUser)
	}
	for _, v := range pod.Volumes {
		if v.Secret != nil && (v.Secret.DefaultMode&0o040 == 0 || v.Secret.DefaultMode&0o007 != 0) {
			t.Errorf("volume %s mode %o: want group-readable and closed to others", v.Name, v.Secret.DefaultMode)
		}
	}
}

// TestTheChartRendersTheRunLimits checks the defaults and an override reach
// the controller's config.
func TestTheChartRendersTheRunLimits(t *testing.T) {
	requireHelm(t)
	render := func(extra ...string) (config.Config, error) {
		args := append([]string{"template", "orthanc", "../../charts/orthanc", "--namespace", "orthanc",
			"--values", "../../charts/orthanc/ci/test-values.yaml", "--show-only", "templates/configmap.yaml"}, extra...)
		out, err := exec.Command("helm", args...).Output()
		if err != nil {
			return config.Config{}, err
		}
		var cm struct {
			Data map[string]string `json:"data"`
		}
		if err := yaml.Unmarshal(out, &cm); err != nil {
			t.Fatal(err)
		}
		return config.Parse(strings.NewReader(cm.Data["config.json"]))
	}
	c, err := render()
	if err != nil || c.MaxConcurrentRuns != 2 || c.UsageLimitBackoff != 30*time.Minute {
		t.Errorf("defaults: %+v, %v", c, err)
	}
	c, err = render("--set", "maxConcurrentRuns=4", "--set", "usageLimitBackoff=1h")
	if err != nil || c.MaxConcurrentRuns != 4 || c.UsageLimitBackoff != time.Hour {
		t.Errorf("overrides: %+v, %v", c, err)
	}
	if _, err := render("--set", "maxConcurrentRuns=0"); err == nil {
		t.Error("the chart accepted maxConcurrentRuns: 0")
	}
}

// renderConfig renders the chart's config.json and parses it as the controller does.
func renderConfig(t *testing.T, extra ...string) config.Config {
	t.Helper()
	out, err := render(t, "templates/configmap.yaml", extra...)
	if err != nil {
		t.Fatal(err)
	}
	var cm struct {
		Data map[string]string `json:"data"`
	}
	if err := yaml.Unmarshal([]byte(out), &cm); err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(strings.NewReader(cm.Data["config.json"]))
	if err != nil {
		t.Fatalf("the controller rejects the chart's config: %v", err)
	}
	return c
}

func TestTheChartPassesTheTiersThroughAndRefusesBadOnes(t *testing.T) {
	if got := renderConfig(t).Tiers; !maps.Equal(got, tier.Defaults()) {
		t.Errorf("default tiers = %+v", got)
	}
	got := renderConfig(t, "--set", "tiers.small.model=claude-opus-5-6,tiers.small.effort=low").Tiers
	if got["small"] != (tier.Setting{Model: "claude-opus-5-6", Effort: "low"}) || got["normal"] != tier.Defaults()["normal"] {
		t.Errorf("tiers = %+v", got)
	}
	for _, bad := range []string{"tiers.tiny.model=opus", "tiers.small.effort=huge", "tiers.small.model=a b", "tiers.small.modle=opus"} {
		if _, err := render(t, "templates/configmap.yaml", "--set", bad); err == nil {
			t.Errorf("the chart accepted %s", bad)
		}
	}
}

// TestTheChartPassesTheAgentAffinityThrough checks agent.affinity reaches the
// controller's config, and that it is unset by default.
func TestTheChartPassesTheAgentAffinityThrough(t *testing.T) {
	parse := func(extra ...string) config.Config { return renderConfig(t, extra...) }
	if a := parse().Agent.Affinity; a != nil {
		t.Errorf("default affinity = %+v, want none", a)
	}
	a := parse("--set-json", `agent.affinity={"nodeAffinity":{"preferredDuringSchedulingIgnoredDuringExecution":[{"weight":100,"preference":{"matchExpressions":[{"key":"kubernetes.io/hostname","operator":"NotIn","values":["slow"]}]}}]}}`).Agent.Affinity
	if a == nil || a.NodeAffinity == nil || len(a.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution) != 1 {
		t.Fatalf("affinity = %+v, want the one preferred term", a)
	}
	term := a.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution[0]
	if term.Weight != 100 || term.Preference.MatchExpressions[0].Values[0] != "slow" {
		t.Errorf("term = %+v", term)
	}
}

// TestTheChartPassesLogLinksThroughUnchanged guards the encoding rule: a link
// template is stored already URL-encoded, so Helm must not re-escape its '%'
// or '{'.
func TestTheChartPassesLogLinksThroughUnchanged(t *testing.T) {
	requireHelm(t)
	const tmpl = "https://grafana.example.com/explore?schemaVersion=1&panes=%7B%22expr%22:%22%7Bnamespace=%5C%22orthanc%5C%22,%20pod=~%5C%22{job}-.*%5C%22%7D%22,%22from%22:%22{from}%22,%22to%22:%22{to}%22%7D"
	live := strings.Replace(tmpl, "{to}", "now", 1)
	vals := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(vals, []byte("logsURL: '"+tmpl+"'\nliveURL: '"+live+"'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("helm", "template", "orthanc", "../../charts/orthanc",
		"--namespace", "orthanc", "--values", "../../charts/orthanc/ci/test-values.yaml", "--values", vals,
		"--show-only", "templates/configmap.yaml").Output()
	if err != nil {
		t.Fatalf("helm template: %v", err)
	}
	var cm struct {
		Data map[string]string `json:"data"`
	}
	if err := yaml.Unmarshal(out, &cm); err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(strings.NewReader(cm.Data["config.json"]))
	if err != nil {
		t.Fatalf("the controller rejects the chart's config: %v", err)
	}
	if c.LogsURL != tmpl {
		t.Errorf("LogsURL = %q, want it unchanged", c.LogsURL)
	}
	if c.LiveURL != live {
		t.Errorf("LiveURL = %q, want it unchanged", c.LiveURL)
	}
}

// render returns helm's output for one template of the chart.
func render(t *testing.T, tmpl string, extra ...string) (string, error) {
	t.Helper()
	requireHelm(t)
	args := append([]string{"template", "orthanc", "../../charts/orthanc", "--namespace", "orthanc",
		"--values", "../../charts/orthanc/ci/test-values.yaml", "--show-only", tmpl}, extra...)
	var stderr bytes.Buffer
	cmd := exec.Command("helm", args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, stderr.String())
	}
	return string(out), nil
}

func TestTheDeploymentExposesTheMetricsPortAndScrapeAnnotations(t *testing.T) {
	out, err := render(t, "templates/deployment.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		Spec struct {
			Template struct {
				Metadata struct {
					Annotations map[string]string `json:"annotations"`
				} `json:"metadata"`
				Spec struct {
					Containers []struct {
						Args  []string `json:"args"`
						Ports []struct {
							Name          string `json:"name"`
							ContainerPort int    `json:"containerPort"`
						} `json:"ports"`
					} `json:"containers"`
				} `json:"spec"`
			} `json:"template"`
		} `json:"spec"`
	}
	if err := yaml.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	ann := d.Spec.Template.Metadata.Annotations
	if ann["prometheus.io/scrape"] != "true" || ann["prometheus.io/port"] != "9090" || ann["prometheus.io/path"] != "/metrics" {
		t.Errorf("annotations = %v", ann)
	}
	c := d.Spec.Template.Spec.Containers[0]
	if len(c.Ports) != 1 || c.Ports[0].ContainerPort != 9090 || c.Ports[0].Name != "metrics" {
		t.Errorf("ports = %+v", c.Ports)
	}
	if !strings.Contains(strings.Join(c.Args, " "), "--metrics-addr :9090") {
		t.Errorf("args = %v", c.Args)
	}

	out, err = render(t, "templates/deployment.yaml", "--set", "metrics.port=9191")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`prometheus.io/port: "9191"`, "containerPort: 9191", `":9191"`} {
		if !strings.Contains(out, want) {
			t.Errorf("with metrics.port=9191 the deployment lacks %q:\n%s", want, out)
		}
	}
}

func TestTheNetworkPolicyAdmitsScrapesOnlyOnTheMetricsPort(t *testing.T) {
	controllerPolicy := func(extra ...string) (map[string]any, error) {
		out, err := render(t, "templates/networkpolicy.yaml", extra...)
		if err != nil {
			return nil, err
		}
		first, _, _ := strings.Cut(out, "\n---\n")
		var p map[string]any
		return p, yaml.Unmarshal([]byte(first), &p)
	}
	p, err := controllerPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if spec := p["spec"].(map[string]any); spec["ingress"] != nil {
		t.Errorf("with no scrapeFrom the controller has ingress rules: %v", spec["ingress"])
	}

	p, err = controllerPolicy("--set-json", `metrics.scrapeFrom=[{"matchLabels":{"k8s:io.kubernetes.pod.namespace":"monitoring","app.kubernetes.io/name":"alloy"}}]`)
	if err != nil {
		t.Fatal(err)
	}
	ingress := p["spec"].(map[string]any)["ingress"].([]any)
	if len(ingress) != 1 {
		t.Fatalf("ingress = %v", ingress)
	}
	rule := ingress[0].(map[string]any)
	from := rule["fromEndpoints"].([]any)[0].(map[string]any)["matchLabels"].(map[string]any)
	if from["app.kubernetes.io/name"] != "alloy" || from["k8s:io.kubernetes.pod.namespace"] != "monitoring" {
		t.Errorf("fromEndpoints = %v", rule["fromEndpoints"])
	}
	ports := rule["toPorts"].([]any)
	if len(ports) != 1 {
		t.Fatalf("toPorts = %v", ports)
	}
	only := ports[0].(map[string]any)["ports"].([]any)
	if len(only) != 1 || only[0].(map[string]any)["port"] != "9090" || only[0].(map[string]any)["protocol"] != "TCP" {
		t.Errorf("ports = %v, want 9090/TCP only", only)
	}
}

func TestThePodMonitorRendersOnlyWhenEnabled(t *testing.T) {
	if _, err := render(t, "templates/podmonitor.yaml"); err == nil {
		t.Error("a PodMonitor rendered by default")
	}
	out, err := render(t, "templates/podmonitor.yaml", "--set", "metrics.podMonitor.enabled=true")
	if err != nil {
		t.Fatal(err)
	}
	var pm struct {
		Kind string `json:"kind"`
		Spec struct {
			Selector struct {
				MatchLabels map[string]string `json:"matchLabels"`
			} `json:"selector"`
			Endpoints []struct {
				Port string `json:"port"`
				Path string `json:"path"`
			} `json:"podMetricsEndpoints"`
		} `json:"spec"`
	}
	if err := yaml.Unmarshal([]byte(out), &pm); err != nil {
		t.Fatal(err)
	}
	if pm.Kind != "PodMonitor" || pm.Spec.Selector.MatchLabels["app.kubernetes.io/name"] != "orthanc" ||
		len(pm.Spec.Endpoints) != 1 || pm.Spec.Endpoints[0].Port != "metrics" || pm.Spec.Endpoints[0].Path != "/metrics" {
		t.Errorf("PodMonitor = %+v\n%s", pm, out)
	}
}

// TestRetroIsOffUntilTheValueIsSet checks what retro.enabled turns on: the
// controller's setting, and exactly the ConfigMap permissions it needs.
func TestRetroIsOffUntilTheValueIsSet(t *testing.T) {
	type rule struct {
		APIGroups []string `json:"apiGroups"`
		Resources []string `json:"resources"`
		Verbs     []string `json:"verbs"`
	}
	load := func(extra ...string) (config.Config, []rule) {
		t.Helper()
		out, err := render(t, "templates/configmap.yaml", extra...)
		if err != nil {
			t.Fatal(err)
		}
		var cm struct {
			Data map[string]string `json:"data"`
		}
		if err := yaml.Unmarshal([]byte(out), &cm); err != nil {
			t.Fatal(err)
		}
		c, err := config.Parse(strings.NewReader(cm.Data["config.json"]))
		if err != nil {
			t.Fatalf("the controller rejects the chart's config: %v", err)
		}
		if out, err = render(t, "templates/rbac.yaml", extra...); err != nil {
			t.Fatal(err)
		}
		for _, doc := range strings.Split(out, "\n---\n") {
			var role struct {
				Kind  string `json:"kind"`
				Rules []rule `json:"rules"`
			}
			if err := yaml.Unmarshal([]byte(doc), &role); err != nil {
				t.Fatal(err)
			}
			if role.Kind == "Role" {
				return c, role.Rules
			}
		}
		t.Fatal("no Role")
		return c, nil
	}

	c, off := load()
	want := []rule{
		{[]string{"batch"}, []string{"jobs"}, []string{"create", "get", "list", "watch", "update", "patch", "delete"}},
		{[]string{""}, []string{"secrets", "configmaps"}, []string{"create"}},
		{[]string{""}, []string{"pods"}, []string{"list"}},
		{[]string{""}, []string{"pods/log"}, []string{"get"}},
	}
	if c.Retro.Enabled || !reflect.DeepEqual(off, want) {
		t.Errorf("by default: enabled = %v, rules = %v", c.Retro.Enabled, off)
	}
	c, on := load("--set", "retro.enabled=true", "--set", "labContext=petebeegle-lab/context")
	want = append(want, rule{[]string{""}, []string{"configmaps"}, []string{"list", "delete"}})
	if !c.Retro.Enabled || !reflect.DeepEqual(on, want) {
		t.Errorf("turned on: enabled = %v, rules = %v", c.Retro.Enabled, on)
	}
}
