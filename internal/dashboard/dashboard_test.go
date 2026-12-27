// Package dashboard_test checks the Grafana dashboard that the chart ships
// against what orthanc and Claude Code emit. It has no code of its own to test:
// the dashboard is JSON.
package dashboard_test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/metrics"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

const dashboardFile = "../../charts/orthanc/dashboards/live.json"

type source struct {
	Type string `json:"type"`
	UID  string `json:"uid"`
}

type target struct {
	Datasource source `json:"datasource"`
	Expr       string `json:"expr"`
	Direction  string `json:"direction"`
	MaxLines   int    `json:"maxLines"`
}

type panel struct {
	ID          int      `json:"id"`
	Type        string   `json:"type"`
	Title       string   `json:"title"`
	Datasource  source   `json:"datasource"`
	Targets     []target `json:"targets"`
	FieldConfig struct {
		Defaults struct {
			Links []struct {
				URL string `json:"url"`
			} `json:"links"`
		} `json:"defaults"`
	} `json:"fieldConfig"`
	Options struct {
		SortOrder string `json:"sortOrder"`
	} `json:"options"`
}

type board struct {
	ID         *int    `json:"id"`
	UID        string  `json:"uid"`
	Title      string  `json:"title"`
	Refresh    string  `json:"refresh"`
	Panels     []panel `json:"panels"`
	Templating struct {
		List []struct {
			Name  string `json:"name"`
			Type  string `json:"type"`
			Query string `json:"query"`
		} `json:"list"`
	} `json:"templating"`
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func load(t *testing.T) board {
	t.Helper()
	var b board
	if err := json.Unmarshal([]byte(readFile(t, dashboardFile)), &b); err != nil {
		t.Fatal(err)
	}
	return b
}

// panel returns the panel whose title starts with title.
func (b board) panel(t *testing.T, title string) panel {
	t.Helper()
	for _, p := range b.Panels {
		if strings.HasPrefix(p.Title, title) {
			return p
		}
	}
	t.Fatalf("the dashboard has no %q panel", title)
	return panel{}
}

// query returns the panel's one query, for a run's Job in the orthanc namespace.
func (b board) query(t *testing.T, title, job string) string {
	t.Helper()
	p := b.panel(t, title)
	if len(p.Targets) != 1 {
		t.Fatalf("panel %q has %d queries, want 1", title, len(p.Targets))
	}
	q := strings.NewReplacer("${namespace}", "orthanc", "${job}", job).Replace(p.Targets[0].Expr)
	if strings.Contains(q, "$") {
		t.Fatalf("panel %q uses a variable this test doesn't fill: %s", title, q)
	}
	return q
}

func TestTheDashboardFitsAnyGrafana(t *testing.T) {
	b := load(t)
	if b.UID != "orthanc-live" || b.Title != "Orthanc - Live" || b.ID != nil {
		t.Errorf("uid %q, title %q, id %v; want orthanc-live, Orthanc - Live and none", b.UID, b.Title, b.ID)
	}
	vars := map[string]string{}
	for _, v := range b.Templating.List {
		vars[v.Name] = v.Type + " " + v.Query
	}
	want := map[string]string{"prometheus": "datasource prometheus", "loki": "datasource loki", "namespace": "textbox orthanc", "job": "textbox "}
	for name, v := range want {
		if vars[name] != v {
			t.Errorf("variable %s = %q, want %q", name, vars[name], v)
		}
	}
	for _, p := range b.Panels {
		used := []source{p.Datasource}
		for _, q := range p.Targets {
			used = append(used, q.Datasource)
		}
		for _, s := range used {
			if s.UID != "${"+s.Type+"}" || want[s.Type] == "" {
				t.Errorf("panel %q reads from %+v, want one of the datasource variables", p.Title, s)
			}
		}
	}
	if raw := readFile(t, dashboardFile); strings.Contains(raw, "://") || strings.Contains(raw, "homelab") {
		t.Error("the dashboard names a site of its own")
	}
}

func TestClickingARowSelectsItsRun(t *testing.T) {
	links := load(t).panel(t, "Active runs").FieldConfig.Defaults.Links
	if len(links) != 1 || !strings.HasPrefix(links[0].URL, "/d/orthanc-live/") || !strings.Contains(links[0].URL, "var-job=${__data.fields.job_name}") {
		t.Errorf("links = %+v, want one that sets job to the row's job_name", links)
	}
}

func TestTheFeedIsNewestFirstAndTheResultsShowOnlyTheLast(t *testing.T) {
	b := load(t)
	if b.Refresh != "10s" {
		t.Errorf("refresh = %q, want 10s", b.Refresh)
	}
	for title, only := range map[string]bool{"Live feed": false, "Result": true, "Outcome": true} {
		p := b.panel(t, title)
		q := p.Targets[0]
		if p.Type != "logs" || p.Options.SortOrder != "Descending" || q.Direction != "backward" || (q.MaxLines == 1) != only {
			t.Errorf("panel %q: %s, %s, %+v", title, p.Type, p.Options.SortOrder, q)
		}
	}
}

var (
	metricName = regexp.MustCompile(`\borthanc_\w+`)
	grouping   = regexp.MustCompile(`by \(([^)]*)\)`)
	labelJoin  = regexp.MustCompile(`label_join\(\w+, "(\w+)", "[^"]*", ([^)]*)\)`)
	word       = regexp.MustCompile(`\w+`)
)

func TestTheTableReadsMetricsAndLabelsThatOrthancExports(t *testing.T) {
	rec := metrics.NewRecorder()
	now := time.Unix(1_800_000_000, 0)
	rec.ActiveRuns([]metrics.ActiveRun{{Repo: "o/r", Issue: 7, Lane: lane.Building, Job: "orthanc-7-aa", Started: now, Deadline: now.Add(time.Hour)}})
	w := httptest.NewRecorder()
	rec.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	exported := map[string][]string{} // labels by metric
	for l := range strings.Lines(w.Body.String()) {
		if name, rest, ok := strings.Cut(l, "{"); ok {
			for _, m := range regexp.MustCompile(`(\w+)="`).FindAllStringSubmatch(rest, -1) {
				exported[name] = append(exported[name], m[1])
			}
		}
	}

	targets := load(t).panel(t, "Active runs").Targets
	if len(targets) != 2 {
		t.Fatalf("%d queries, want the start and the time left", len(targets))
	}
	for _, q := range targets {
		names := metricName.FindAllString(q.Expr, -1)
		if len(names) != 1 || exported[names[0]] == nil {
			t.Fatalf("%s reads %v; orthanc exports %v", q.Expr, names, exported)
		}
		have := slices.Clone(exported[names[0]])
		var used []string
		if m := labelJoin.FindStringSubmatch(q.Expr); m != nil {
			used = word.FindAllString(m[2], -1)
			have = append(have, m[1])
		}
		if m := grouping.FindStringSubmatch(q.Expr); m != nil {
			used = append(used, word.FindAllString(m[1], -1)...)
		}
		if !slices.Contains(used, "job_name") {
			t.Errorf("%s keeps no job_name", q.Expr)
		}
		for _, l := range used {
			if !slices.Contains(have, l) {
				t.Errorf("%s uses the label %s; the metric has %v", q.Expr, l, have)
			}
		}
	}
}

// logcli ignores the stream selector on standard input, so it is checked here.
func TestTheQueriesSelectTheRightContainers(t *testing.T) {
	b := load(t)
	job, _, _ := runner.Build(runner.Run{ID: "aa", Repo: "o/r", Issue: 7, Lane: lane.Building}, runner.Options{Namespace: "orthanc"})
	steps := job.Spec.Template.Spec.InitContainers
	if !slices.ContainsFunc(steps, func(c corev1.Container) bool { return c.Name == "claude" }) {
		t.Fatal("a run's Job has no claude step")
	}
	for _, title := range []string{"Live feed", "Result"} {
		q := b.query(t, title, job.Name)
		m := regexp.MustCompile(`^\{namespace="orthanc", container="claude", pod=~"([^"]+)"\} `).FindStringSubmatch(q)
		if m == nil {
			t.Errorf("%s: %s", title, q)
			continue
		}
		pods := regexp.MustCompile("^(?:" + m[1] + ")$") // Loki anchors it
		if !pods.MatchString(job.Name+"-x2k9p") || pods.MatchString("orthanc-71-aa-x2k9p") || pods.MatchString("orthanc-7-aab-x2k9p") {
			t.Errorf("%s selects the wrong pods: %s", title, m[1])
		}
	}
	if q := b.query(t, "Outcome", job.Name); !strings.HasPrefix(q, `{namespace="orthanc", container="controller"} `) {
		t.Errorf("Outcome: %s", q)
	}
	if !strings.Contains(readFile(t, "../../charts/orthanc/templates/deployment.yaml"), "- name: controller\n") {
		t.Error("the chart's container is no longer called controller")
	}
}

func TestTheDocsMatchTheDashboard(t *testing.T) {
	page := readFile(t, "../../docs/dashboard.md")
	oldest := regexp.MustCompile(`(?m)^LOGCLI_MIN_VERSION := v(\S+)$`).FindStringSubmatch(readFile(t, "../../Makefile"))
	if oldest == nil {
		t.Fatal("the Makefile has no LOGCLI_MIN_VERSION")
	}
	for _, want := range []string{
		"Loki " + oldest[1],
		"charts/orthanc/dashboards/live.json",
		"liveURL: https://grafana.example.com/d/orthanc-live/live?var-job={job}&from={from}&to=now\n",
		"logsURL: https://grafana.example.com/d/orthanc-live/live?var-job={job}&from={from}&to={to}\n",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("docs/dashboard.md lacks %q", want)
		}
	}
}

// eachLogcli runs f with every logcli that `make dashboard` names. Plain
// `go test` names none: it stays offline.
func eachLogcli(t *testing.T, f func(t *testing.T, run func(query, input string) string)) {
	t.Helper()
	bins := filepath.SplitList(os.Getenv("LOGCLI"))
	if len(bins) == 0 {
		t.Skip("LOGCLI is not set; `make dashboard` runs this")
	}
	for _, bin := range bins {
		t.Run(filepath.Base(bin), func(t *testing.T) {
			f(t, func(query, input string) string {
				t.Helper()
				cmd := exec.Command(bin, "--stdin", "--quiet", "query", "--output=raw", query)
				cmd.Stdin = strings.NewReader(input)
				var out, errs bytes.Buffer
				cmd.Stdout, cmd.Stderr = &out, &errs
				if err := cmd.Run(); err != nil {
					t.Fatalf("%v: %s\nquery: %s", err, errs.String(), query)
				}
				return out.String()
			})
		})
	}
}

// The long command is cut at 120 bytes, as Loki counts them: é is two.
func TestTheFeedShowsTextAndToolCallsAndNothingElse(t *testing.T) {
	want := `I'll read the code first.
Then write {{.a_test}}.
→ Read: /workspace/repo/main.go
→ Grep: func main
→ Bash: go test ./... go vet ./...
→ Bash: Run the checks
→ Bash: printf 'é%s\n' ` + strings.Repeat("x", 104) + `
→ TodoWrite
→ Agent: Look for callers
    Two callers.
    Both in main.go.
    → Read: /workspace/repo/cli.go
Done.
`
	q := load(t).query(t, "Live feed", "orthanc-7-run1")
	eachLogcli(t, func(t *testing.T, run func(query, input string) string) {
		if got := run(q, readFile(t, "testdata/claude.jsonl")); got != want {
			t.Errorf("the feed is\n%s\nwant\n%s", got, want)
		}
	})
}

// logcli ignores a line limit on standard input, so both results come back. The
// panel's own limit is checked above.
func TestTheResultShowsTokensCostAndHowClaudeStopped(t *testing.T) {
	const want = `error_during_execution (aborted) | 4 turns in 0m59s | 0.05 USD | tokens: 120 in, 5600 out, 98000 cache read, 4000 cache write
success (completed) | 23 turns in 12m5s | 1.23 USD | tokens: 120 in, 5600 out, 98000 cache read, 4000 cache write
`
	q := load(t).query(t, "Result", "orthanc-7-run1")
	eachLogcli(t, func(t *testing.T, run func(query, input string) string) {
		if got := run(q, readFile(t, "testdata/claude.jsonl")); got != want {
			t.Errorf("the results are\n%s\nwant\n%s", got, want)
		}
	})
}

// testdata/controller.jsonl is the line the engine logs: a test in
// internal/engine compares the two.
func TestTheOutcomeIsTheChosenRunsOnly(t *testing.T) {
	line := readFile(t, "testdata/controller.jsonl")
	log := `{"level":"INFO","msg":"launched","issue":7,"run":"run1"}` + "\n" +
		strings.Replace(line, "orthanc-7-run1", "orthanc-7-run10", 1) + line +
		strings.Replace(line, "run finished", "acting", 1) +
		"run finished orthanc-7-run1, but not JSON\n"
	b := load(t)
	eachLogcli(t, func(t *testing.T, run func(query, input string) string) {
		if got := run(b.query(t, "Outcome", "orthanc-7-run1"), log); got != "summary (building)\n" {
			t.Errorf("the outcome is %q, want one summary", got)
		}
		if got := run(b.query(t, "Outcome", "orthanc-8-other"), log); got != "" {
			t.Errorf("a run with no line has the outcome %q", got)
		}
	})
}

// Loki guesses a line's level from the raw event, where "is_error":false is
// enough to call it an error, and Grafana shows the guess beside the line.
func TestTheRunsOwnPanelsDropLokisGuessAtALevel(t *testing.T) {
	b := load(t)
	for _, title := range []string{"Result", "Live feed"} {
		if q := b.query(t, title, "orthanc-7-aa"); !strings.HasSuffix(q, "\n| drop detected_level") {
			t.Errorf("%s doesn't drop detected_level:\n%s", title, q)
		}
	}
}
