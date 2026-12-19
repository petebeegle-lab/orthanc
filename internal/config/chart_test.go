package config_test

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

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
