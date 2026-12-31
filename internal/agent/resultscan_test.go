package agent_test

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agent"
	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

// The run's credentials in these tests, and their base64 forms.
const (
	claudeCred    = "sk-ant-oat01-SECRETVALUE?>"
	claudeCredB64 = "c2stYW50LW9hdDAxLVNFQ1JFVFZBTFVFPz4="
	pushCred      = "ghs_PUSHTOKENVALUE1"
	pushCredB64   = "Z2hzX1BVU0hUT0tFTlZBTFVFMQ=="
)

// jsonEscaped writes every character of s as a \u escape, so that s is only
// there once the JSON is decoded.
func jsonEscaped(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		fmt.Fprintf(&b, `\u%04x`, c)
	}
	return b.String()
}

func TestFinishDropsAResultThatHoldsACredential(t *testing.T) {
	t.Parallel()
	body := func(s string) string { return `{"kind":"summary","body":"it is ` + s + ` ok"}` }
	ticket := func(title, body string) string {
		return `{"kind":"tickets","body":"x","tickets":[{"title":"One","body":"x"},{"title":"` + title + `","body":"` + body + `"}]}`
	}
	tiered := func(tier, reason string) string {
		return `{"kind":"tickets","body":"x","tickets":[{"title":"One","body":"x"},{"title":"Two","body":"x","tier":"` + tier + `","tierReason":"` + reason + `"}]}`
	}
	proposal := func(repo, title, body string) string {
		return `{"kind":"summary","body":"x","proposals":[{"repo":"o/r","title":"One","body":"x"},{"repo":"` + repo + `","title":"` + title + `","body":"` + body + `"}]}`
	}
	results := map[string]string{
		"plain":                              body(claudeCred),
		"base64":                             body(claudeCredB64),
		"base64 without padding":             body(strings.TrimRight(claudeCredB64, "=")),
		"JSON-escaped":                       body(jsonEscaped(claudeCred)),
		"JSON-escaped in part":               body(`\u0073` + claudeCred[1:]),
		"JSON-escaped base64":                body(jsonEscaped(claudeCredB64)),
		"escaped in the kind":                `{"kind":"` + jsonEscaped(claudeCred) + `","body":"x"}`,
		"in JSON that does not parse":        `{"kind":"summary","body":"` + claudeCred,
		"in a field nothing reads":           `{"kind":"summary","body":"x","note":"` + claudeCred + `"}`,
		"in a ticket's title":                ticket(claudeCred, "x"),
		"in a ticket's body":                 ticket("Two", claudeCred),
		"JSON-escaped in a ticket's title":   ticket(jsonEscaped(claudeCred), "x"),
		"JSON-escaped in a ticket's body":    ticket("Two", jsonEscaped(claudeCred)),
		"in a ticket's tier":                 tiered(claudeCred, "x"),
		"in a ticket's tier reason":          tiered("small", claudeCred),
		"JSON-escaped in a ticket's tier":    tiered(jsonEscaped(claudeCred), "x"),
		"JSON-escaped in its tier's reason":  tiered("small", jsonEscaped(claudeCred)),
		"in a proposal's title":              proposal("o/r", claudeCred, "x"),
		"JSON-escaped in a proposal's repo":  proposal(jsonEscaped(claudeCred), "Two", "x"),
		"JSON-escaped in a proposal's title": proposal("o/r", jsonEscaped(claudeCred), "x"),
		"JSON-escaped in a proposal's body":  proposal("o/r", "Two", jsonEscaped(claudeCred)),
		"the push token":                     body(pushCred),
		"the push token in base64":           body(pushCredB64),
		"the push token JSON-escaped":        body(jsonEscaped(pushCred)),
		"JSON-escaped in a plan's tier":      `{"kind":"plan","body":"x","tier":"` + jsonEscaped(claudeCred) + `"}`,
		"JSON-escaped in the tier's reason":  `{"kind":"plan","body":"x","tier":"small","tierReason":"` + jsonEscaped(claudeCred) + `"}`,
		"in a remaining check":               `{"kind":"summary","body":"x","remainingChecks":["Look.","` + claudeCred + `"]}`,
		"JSON-escaped in a remaining check":  `{"kind":"summary","body":"x","remainingChecks":["Look.","` + jsonEscaped(claudeCred) + `"]}`,
	}
	for name, content := range results {
		for lane, pushes := range map[string]bool{"a lane that pushes": true, "a lane that does not push": false} {
			t.Run(name+" in "+lane, func(t *testing.T) {
				t.Parallel()
				w := newWorld(t)
				w.cfg.Push = pushes
				w.cfg.Secrets = []string{claudeCred}
				w.cfg.TokenFile = filepath.Join(t.TempDir(), "token")
				writeFile(t, w.cfg.TokenFile, pushCred+"\n")
				if err := agent.Prepare(t.Context(), w.cfg, &bytes.Buffer{}); err != nil {
					t.Fatal(err)
				}
				agentCommits(t, w, "a.txt", "a\n", "feat: a")
				writeFile(t, w.result, content)

				var logs bytes.Buffer
				err := agent.Finish(t.Context(), w.cfg, &logs)

				if err == nil {
					t.Fatalf("Finish = nil, want the run to fail; output %s", logs.String())
				}
				out, parseErr := agentrun.ParseOutcome(strings.NewReader(logs.String()))
				if parseErr != nil {
					t.Fatal(parseErr)
				}
				if out.Result != nil || out.Pushed || !strings.Contains(out.Error, "contains a secret") {
					t.Errorf("outcome = %+v, want no result, no push and the reason", out)
				}
				// The error goes to the step's stderr, so to the logs as well.
				all := logs.String() + err.Error()
				for _, s := range []string{"SECRETVALUE", "PUSHTOKEN", claudeCredB64[:20], pushCredB64[:20], jsonEscaped(claudeCred)[:30], jsonEscaped(pushCred)[:30]} {
					if strings.Contains(all, s) {
						t.Errorf("finish's output holds %q: %s", s, all)
					}
				}
				if _, ok := remoteHas(t, w, "refs/heads/"+w.cfg.Branch); ok {
					t.Error("the commits were pushed")
				}
			})
		}
	}
}
