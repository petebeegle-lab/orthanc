// Package metrics is a small Prometheus exporter: counters, gauges and
// histograms with labels, served in the text format (version 0.0.4). It exists
// so orthanc needs no client library for three kinds of metric.
//
// The values live in memory and start again at zero when the controller
// restarts, which Prometheus's rate and increase functions allow for. They are
// telemetry, not state: see docs/decisions.md, "Metrics are in-memory
// counters".
package metrics

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/tier"
)

// ContentType is the exposition format's media type.
const ContentType = "text/plain; version=0.0.4; charset=utf-8"

// Registry holds metrics and serves them.
type Registry struct {
	mu      sync.Mutex
	metrics []*family
	names   map[string]bool
}

// NewRegistry returns an empty Registry.
func NewRegistry() *Registry { return &Registry{names: map[string]bool{}} }

type family struct {
	name, help, kind string
	labels           []string
	buckets          []float64 // histograms only, ascending
	series           map[string]*series
}

type series struct {
	values []string
	value  float64  // counters: the total; histograms: the sum
	counts []uint64 // histograms: observations per bucket, not cumulative
	n      uint64   // histograms: observation count
}

// Counter is a labelled monotonic counter.
type Counter struct {
	r *Registry
	f *family
}

// Gauge is a labelled value that can go up and down.
type Gauge struct {
	r *Registry
	f *family
}

// Histogram is a labelled histogram.
type Histogram struct {
	r *Registry
	f *family
}

func (r *Registry) add(f *family) *family {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.names[f.name] {
		panic("metrics: duplicate metric " + f.name)
	}
	r.names[f.name] = true
	f.series = map[string]*series{}
	r.metrics = append(r.metrics, f)
	return f
}

// Counter registers a counter. It panics on a duplicate name.
func (r *Registry) Counter(name, help string, labels ...string) *Counter {
	return &Counter{r, r.add(&family{name: name, help: help, kind: "counter", labels: labels})}
}

// Gauge registers a gauge. It panics on a duplicate name.
func (r *Registry) Gauge(name, help string, labels ...string) *Gauge {
	return &Gauge{r, r.add(&family{name: name, help: help, kind: "gauge", labels: labels})}
}

// Histogram registers a histogram with the given upper bounds (ascending; the
// +Inf bucket is implicit). It panics on a duplicate name.
func (r *Registry) Histogram(name, help string, buckets []float64, labels ...string) *Histogram {
	return &Histogram{r, r.add(&family{name: name, help: help, kind: "histogram", labels: labels, buckets: buckets})}
}

// Names returns the registered metrics' names, in order.
func (r *Registry) Names() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, f := range r.metrics {
		out = append(out, f.name)
	}
	return out
}

func (r *Registry) get(f *family, values []string) *series {
	if len(values) != len(f.labels) {
		panic(fmt.Sprintf("metrics: %s takes %d label values, got %d", f.name, len(f.labels), len(values)))
	}
	k := strings.Join(values, "\xff")
	s, ok := f.series[k]
	if !ok {
		s = &series{values: slices.Clone(values)}
		if f.kind == "histogram" {
			s.counts = make([]uint64, len(f.buckets))
		}
		f.series[k] = s
	}
	return s
}

// Add increases the series by v, which must not be negative.
func (c *Counter) Add(v float64, labelValues ...string) {
	if v < 0 {
		return
	}
	c.r.mu.Lock()
	defer c.r.mu.Unlock()
	c.r.get(c.f, labelValues).value += v
}

// Set sets the series to v.
func (g *Gauge) Set(v float64, labelValues ...string) {
	g.r.mu.Lock()
	defer g.r.mu.Unlock()
	g.r.get(g.f, labelValues).value = v
}

// Sample is one series of a gauge.
type Sample struct {
	Value  float64
	Labels []string // the label values
}

// Replace makes samples the gauge's only series, so one that has gone is no
// longer served.
func (g *Gauge) Replace(samples []Sample) {
	g.r.mu.Lock()
	defer g.r.mu.Unlock()
	clear(g.f.series)
	for _, s := range samples {
		g.r.get(g.f, s.Labels).value = s.Value
	}
}

// Observe records one observation.
func (h *Histogram) Observe(v float64, labelValues ...string) {
	h.r.mu.Lock()
	defer h.r.mu.Unlock()
	s := h.r.get(h.f, labelValues)
	s.value += v
	s.n++
	if i, _ := slices.BinarySearch(h.f.buckets, v); i < len(s.counts) {
		// BinarySearch finds the first bound >= v, the bucket v belongs to.
		s.counts[i]++
	}
}

// Handler serves the registry's metrics.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", ContentType)
		_ = r.Write(w)
	})
}

// Write writes every metric in the text format, in registration order with
// series sorted by label values.
func (r *Registry) Write(w io.Writer) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var b strings.Builder
	for _, f := range r.metrics {
		if len(f.series) == 0 {
			continue
		}
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", f.name, escapeHelp(f.help), f.name, f.kind)
		all := make([]*series, 0, len(f.series))
		for _, s := range f.series {
			all = append(all, s)
		}
		slices.SortFunc(all, func(x, y *series) int { return slices.Compare(x.values, y.values) })
		for _, s := range all {
			if f.kind != "histogram" {
				fmt.Fprintf(&b, "%s%s %s\n", f.name, labelSet(f.labels, s.values), num(s.value))
				continue
			}
			var cum uint64
			for i, le := range f.buckets {
				cum += s.counts[i]
				fmt.Fprintf(&b, "%s_bucket%s %d\n", f.name, labelSet(f.labels, s.values, "le", num(le)), cum)
			}
			fmt.Fprintf(&b, "%s_bucket%s %d\n", f.name, labelSet(f.labels, s.values, "le", "+Inf"), s.n)
			fmt.Fprintf(&b, "%s_sum%s %s\n", f.name, labelSet(f.labels, s.values), num(s.value))
			fmt.Fprintf(&b, "%s_count%s %d\n", f.name, labelSet(f.labels, s.values), s.n)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func num(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

func escapeHelp(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(s)
}

var escapeValue = strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`)

// labelSet renders {a="x",b="y"}, followed by any extra name, value pairs.
func labelSet(names, values []string, extra ...string) string {
	if len(names) == 0 && len(extra) == 0 {
		return ""
	}
	var parts []string
	for i, n := range names {
		parts = append(parts, n+`="`+escapeValue.Replace(values[i])+`"`)
	}
	for i := 0; i+1 < len(extra); i += 2 {
		parts = append(parts, extra[i]+`="`+escapeValue.Replace(extra[i+1])+`"`)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// Recorder is orthanc's own metrics: what the engine reports about runs.
type Recorder struct {
	*Registry
	runs     *Counter
	duration *Histogram
	queue    *Histogram
	tokens   *Counter
	cost     *Counter
	cfgValid *Gauge
	started  *Gauge
	deadline *Gauge
	card     cardCounters
}

// ActiveRun is a run that has not finished.
type ActiveRun struct {
	Repo     string // owner/name
	Issue    int
	Lane     lane.Lane
	Job      string // the Job's name
	Started  time.Time
	Deadline time.Time // when its time limit ends it; zero if it has none
}

// The Job's name is job_name because Prometheus uses job for the scrape's own.
var activeLabels = []string{"repo", "issue", "lane", "job_name"}

// NewRecorder registers orthanc's metrics in a new Registry.
func NewRecorder() *Recorder {
	r := NewRegistry()
	return &Recorder{
		Registry: r,
		runs:     r.Counter("orthanc_runs_total", "Agent runs that have ended and been handled, by lane and outcome. The tier is that of a build, and empty for other lanes.", "lane", "tier", "outcome"),
		duration: r.Histogram("orthanc_run_duration_seconds", "How long agent runs took, from their Job's start to its end.",
			[]float64{60, 120, 300, 600, 900, 1200, 1800, 2400, 3000}, "lane", "tier", "outcome"),
		queue: r.Histogram("orthanc_run_queue_seconds", "How long a card waited in its lane before its first run started.",
			[]float64{10, 30, 60, 300, 900, 1800, 3600, 7200, 21600}, "lane"),
		tokens:   r.Counter("orthanc_run_tokens_total", "Tokens Claude reported for finished runs; kind is input, output, cache_read or cache_creation.", "lane", "tier", "model", "kind"),
		cost:     r.Counter("orthanc_run_cost_usd_total", "Claude Code's estimate of finished runs' cost at API prices, in USD. Not money spent on a subscription.", "lane", "tier", "model"),
		cfgValid: r.Gauge("orthanc_repo_config_valid", "1 if the repo's .github/orthanc.yaml is valid or absent, 0 if it is invalid and new runs wait.", "repo"),
		started:  r.Gauge("orthanc_run_start_timestamp_seconds", "When each active run started, as a Unix time. The series goes when the run ends.", activeLabels...),
		deadline: r.Gauge("orthanc_run_deadline_timestamp_seconds", "When each active run reaches its time limit, as a Unix time. The series goes when the run ends.", activeLabels...),
		card:     newCardCounters(r),
	}
}

func laneLabel(l lane.Lane) string { return strings.ToLower(string(l)) }

// RunFinished records one run that has ended and been handled. Its tier is empty
// if it isn't a build.
func (m *Recorder) RunFinished(l lane.Lane, outcome, model string, t tier.Tier, d time.Duration, u *agentrun.Usage) {
	ln, tl := laneLabel(l), string(t)
	m.runs.Add(1, ln, tl, outcome)
	m.duration.Observe(d.Seconds(), ln, tl, outcome)
	if u == nil {
		return
	}
	for kind, n := range tokensByKind(*u) {
		if n > 0 {
			m.tokens.Add(float64(n), ln, tl, model, kind)
		}
	}
	if u.CostUSD > 0 {
		m.cost.Add(u.CostUSD, ln, tl, model)
	}
}

// RepoConfigValid records whether repo's settings file lets runs launch.
func (m *Recorder) RepoConfigValid(repo string, valid bool) {
	v := 0.0
	if valid {
		v = 1
	}
	m.cfgValid.Set(v, repo)
}

// ActiveRuns records which runs are going now, in place of the ones before.
func (m *Recorder) ActiveRuns(runs []ActiveRun) {
	var started, deadline []Sample
	for _, r := range runs {
		labels := []string{r.Repo, strconv.Itoa(r.Issue), laneLabel(r.Lane), r.Job}
		started = append(started, Sample{float64(r.Started.Unix()), labels})
		if !r.Deadline.IsZero() {
			deadline = append(deadline, Sample{float64(r.Deadline.Unix()), labels})
		}
	}
	m.started.Replace(started)
	m.deadline.Replace(deadline)
}

// Queued records how long a card waited for its first run in a lane.
func (m *Recorder) Queued(l lane.Lane, wait time.Duration) {
	m.queue.Observe(max(wait, 0).Seconds(), laneLabel(l))
}
