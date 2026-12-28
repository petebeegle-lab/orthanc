package config

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/petebeegle-lab/orthanc/internal/docscheck"
	"github.com/petebeegle-lab/orthanc/internal/tier"
)

// jsonKeys lists the JSON key of each field of v, prefixed.
func jsonKeys(v any, prefix string) []string {
	var keys []string
	t := reflect.TypeOf(v)
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			keys = append(keys, prefix+name)
		}
	}
	return keys
}

// configKeys is every key of the controller's JSON config, as the docs name
// them: nested keys carry their path.
func configKeys() []string {
	keys := jsonKeys(file{}, "")
	keys = append(keys, jsonKeys(agentFile{}, "agent.")...)
	keys = append(keys, jsonKeys(Board{}, "boards[].")...)
	keys = append(keys, jsonKeys(retroFile{}, "retro.")...)
	keys = append(keys, jsonKeys(tier.Setting{}, "tiers.<tier>.")...)
	return keys
}

func TestEveryConfigKeyIsDocumented(t *testing.T) {
	docscheck.Missing(t, "../../docs/configuration.md", configKeys())
}

func TestConfigKeyCheckReportsAnUndocumentedKey(t *testing.T) {
	got := docscheck.FindMissing("../../docs/configuration.md", append(configKeys(), "notAKey"))
	if len(got) != 1 || got[0] != "notAKey" {
		t.Errorf("missing = %v, want only notAKey", got)
	}
}

func TestConfigKeysIncludeTheNestedOnes(t *testing.T) {
	have := strings.Join(configKeys(), " ")
	for _, want := range []string{"appID", "agent.cpu", "boards[].repos"} {
		if !strings.Contains(have, want) {
			t.Errorf("configKeys lacks %s: %v", want, have)
		}
	}
}

func chartValueKeys(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("../../charts/orthanc/values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]any
	if err := yaml.Unmarshal(b, &values); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	return keys
}

func TestEveryChartValueIsDocumented(t *testing.T) {
	docscheck.Missing(t, "../../docs/helm.md", chartValueKeys(t))
}

func TestChartValueCheckReportsAnUndocumentedValue(t *testing.T) {
	got := docscheck.FindMissing("../../docs/helm.md", append(chartValueKeys(t), "notAValue"))
	if len(got) != 1 || got[0] != "notAValue" {
		t.Errorf("missing = %v, want only notAValue", got)
	}
}
