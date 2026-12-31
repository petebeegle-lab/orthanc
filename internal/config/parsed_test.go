package config

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Two valid documents that set every key, and give each a different value. They
// stay valid when any one key is swapped between them.
const (
	oneDocument = `{
  "appID": 1,
  "privateKeyPath": "/one.pem",
  "pollInterval": "61s",
  "maxConcurrentRuns": 11,
  "usageLimitBackoff": "11m",
  "allowlist": ["alice"],
  "boards": [{"owner": "acme", "project": 1, "repos": ["widgets"]}],
  "agent": {
    "namespace": "one", "image": "agent:1", "claudeTokenSecret": "secret-one", "claudeTokenKey": "key-one",
    "cpu": "1", "memory": "1Gi",
    "affinity": {"nodeAffinity": {"preferredDuringSchedulingIgnoredDuringExecution": [{"weight": 1, "preference": {}}]}}
  },
  "logsURL": "https://logs.example/one/{job}",
  "liveURL": "https://live.example/one/{job}",
  "labContext": "acme/lab-one",
  "retro": {"enabled": true},
  "tiers": {"small": {"model": "model-one", "effort": "low"}}
}`
	otherDocument = `{
  "appID": 2,
  "privateKeyPath": "/other.pem",
  "pollInterval": "62s",
  "maxConcurrentRuns": 12,
  "usageLimitBackoff": "12m",
  "allowlist": ["bob"],
  "boards": [{"owner": "globex", "project": 2, "repos": ["gadgets"]}],
  "agent": {
    "namespace": "other", "image": "agent:2", "claudeTokenSecret": "secret-other", "claudeTokenKey": "key-other",
    "cpu": "3", "memory": "3Gi",
    "affinity": {"nodeAffinity": {"preferredDuringSchedulingIgnoredDuringExecution": [{"weight": 2, "preference": {}}]}}
  },
  "logsURL": "https://logs.example/other/{job}",
  "liveURL": "https://live.example/other/{job}",
  "labContext": "acme/lab-other",
  "retro": {"enabled": false},
  "tiers": {"small": {"model": "model-other", "effort": "high"}}
}`
)

func decodeDocument(t *testing.T, doc string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(doc), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// holder returns the object in doc that holds key, as configKeys names it, and
// the key's last part. A list, such as boards[], stands for its first element, and <tier> for small.
func holder(doc map[string]any, key string) (map[string]any, string) {
	parts := strings.Split(key, ".")
	for _, p := range parts[:len(parts)-1] {
		if p == "<tier>" {
			p = "small" // stands for any of them
		}
		name, isList := strings.CutSuffix(p, "[]")
		next := doc[name]
		if list, ok := next.([]any); isList && ok && len(list) > 0 {
			next = list[0]
		}
		doc, _ = next.(map[string]any)
	}
	return doc, parts[len(parts)-1]
}

func parseDocument(t *testing.T, doc map[string]any) (Config, error) {
	t.Helper()
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return Parse(bytes.NewReader(b))
}

// A key that Parse reads and never copies to Config does nothing. This swaps
// one key at a time and expects another Config.
func TestEveryConfigKeyChangesTheParsedConfig(t *testing.T) {
	original, err := parseDocument(t, decodeDocument(t, oneDocument))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range configKeys() {
		doc := decodeDocument(t, oneDocument)
		to, name := holder(doc, key)
		from, _ := holder(decodeDocument(t, otherDocument), key)
		before, inOne := to[name]
		after, inOther := from[name]
		if !inOne || !inOther || reflect.DeepEqual(before, after) {
			t.Errorf("give %s a different value in each of this test's documents", key)
			continue
		}
		to[name] = after
		got, err := parseDocument(t, doc)
		if err != nil {
			t.Errorf("%s = %v: %v", key, after, err)
			continue
		}
		if reflect.DeepEqual(got, original) {
			t.Errorf("Parse drops %s: changing it from %v to %v gives the same Config", key, before, after)
		}
	}
}
