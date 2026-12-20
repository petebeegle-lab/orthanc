package config_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/petebeegle-lab/orthanc/internal/config"
)

// TestTheChartRendersAConfigTheControllerAccepts renders the Helm chart and
// parses its config.json, so the chart and the controller can't drift apart.
func TestTheChartRendersAConfigTheControllerAccepts(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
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
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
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
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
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

// TestTheChartPassesLogsURLThroughUnchanged guards the encoding rule: the
// template is stored already URL-encoded, so Helm must not re-escape its '%'
// or '{'.
func TestTheChartPassesLogsURLThroughUnchanged(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
	const tmpl = "https://grafana.example.com/explore?schemaVersion=1&panes=%7B%22expr%22:%22%7Bnamespace=%5C%22orthanc%5C%22,%20pod=~%5C%22{job}-.*%5C%22%7D%22,%22from%22:%22{from}%22,%22to%22:%22{to}%22%7D"
	vals := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(vals, []byte("logsURL: '"+tmpl+"'\n"), 0o600); err != nil {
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
}
