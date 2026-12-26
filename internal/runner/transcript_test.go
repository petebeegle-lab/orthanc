package runner_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	stderrors "errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

const transcriptName = "orthanc-7-abc123-transcript"

// logFunc is a LogReader made of a function.
type logFunc func(ctx context.Context, pod, container string) (io.ReadCloser, error)

func (f logFunc) Logs(ctx context.Context, _, pod, container string) (io.ReadCloser, error) {
	return f(ctx, pod, container)
}

func claudeLog(text string) logFunc {
	return func(_ context.Context, pod, container string) (io.ReadCloser, error) {
		if pod != "orthanc-7-abc123-x" || container != "claude" {
			return nil, fmt.Errorf("read %s/%s, want the claude container", pod, container)
		}
		return io.NopCloser(strings.NewReader(text)), nil
	}
}

func finishedRun() runner.State {
	return runner.State{
		ID: "abc123", Repo: "petebeegle-lab/orthanc", Issue: 7, Lane: lane.PlanReview, Branch: "orthanc/7-add-thing",
		Model: "claude-opus-5-6", Phase: runner.Succeeded,
		Created:  time.Date(2026, 12, 26, 9, 59, 0, 0, time.UTC),
		Started:  time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC),
		Finished: time.Date(2026, 12, 26, 10, 30, 0, 0, time.UTC),
	}
}

func runPod() *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "orthanc-7-abc123-x", Namespace: "orthanc",
		Labels: map[string]string{"batch.kubernetes.io/job-name": "orthanc-7-abc123"}}}
}

func transcripts(logs runner.LogReader, objs ...runtime.Object) (*runner.Transcripts, *fake.Clientset) {
	kube := fake.NewClientset(objs...)
	return &runner.Transcripts{Kube: kube, Logs: logs, Namespace: "orthanc"}, kube
}

func saved(t *testing.T, kube *fake.Clientset) *corev1.ConfigMap {
	t.Helper()
	cm, err := kube.CoreV1().ConfigMaps("orthanc").Get(context.Background(), transcriptName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("the transcript was not saved: %v", err)
	}
	return cm
}

func unzip(t *testing.T, cm *corev1.ConfigMap) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(cm.BinaryData["transcript.jsonl.gz"]))
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	return string(b)
}

func save(t *testing.T, s *runner.Transcripts) {
	t.Helper()
	if err := s.Save(context.Background(), finishedRun(), 3); err != nil {
		t.Fatalf("Save: %v", err)
	}
}

func TestATranscriptKeepsTheLogAndWhichRunItWas(t *testing.T) {
	const log = "{\"type\":\"system\"}\n{\"type\":\"result\"}\n"
	s, kube := transcripts(claudeLog(log), runPod())
	save(t, s)

	cm := saved(t, kube)
	if got := unzip(t, cm); got != log {
		t.Errorf("transcript = %q, want %q", got, log)
	}
	if len(cm.OwnerReferences) != 0 {
		t.Errorf("owned by %v: it would be deleted with its Job", cm.OwnerReferences)
	}
	if cm.Immutable == nil || !*cm.Immutable {
		t.Error("the transcript can be changed")
	}
	for k, want := range map[string]string{
		"app.kubernetes.io/managed-by": "orthanc", "orthanc.dev/kind": "transcript", "orthanc.dev/project": "3",
		"orthanc.dev/owner": "petebeegle-lab", "orthanc.dev/repo": "orthanc", "orthanc.dev/issue": "7",
		"orthanc.dev/run": "abc123", "orthanc.dev/lane": "plan-review",
	} {
		if cm.Labels[k] != want {
			t.Errorf("label %s = %q, want %q", k, cm.Labels[k], want)
		}
	}
	for k, want := range map[string]string{
		"orthanc.dev/lane-name": "Plan Review", "orthanc.dev/branch": "orthanc/7-add-thing", "orthanc.dev/model": "claude-opus-5-6",
		"orthanc.dev/started": "2026-12-26T10:00:00Z", "orthanc.dev/finished": "2026-12-26T10:30:00Z",
	} {
		if cm.Annotations[k] != want {
			t.Errorf("annotation %s = %q, want %q", k, cm.Annotations[k], want)
		}
	}
	for _, k := range []string{"orthanc.dev/transcript-cut", "orthanc.dev/transcript-error"} {
		if v, ok := cm.Annotations[k]; ok {
			t.Errorf("a whole transcript has %s = %q", k, v)
		}
	}
}

func TestSavingATranscriptTwiceKeepsTheFirstCopy(t *testing.T) {
	s, kube := transcripts(claudeLog("first\n"), runPod())
	save(t, s)
	s.Logs = claudeLog("second\n")
	save(t, s)
	if got := unzip(t, saved(t, kube)); got != "first\n" {
		t.Errorf("transcript = %q, want the first copy", got)
	}
}

func TestATranscriptThatCannotBeWrittenIsAnError(t *testing.T) {
	s, kube := transcripts(claudeLog("a\n"), runPod())
	kube.PrependReactor("create", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, stderrors.New("quota")
	})
	if err := s.Save(context.Background(), finishedRun(), 3); err == nil || !strings.Contains(err.Error(), "quota") {
		t.Errorf("err = %v, want the write's", err)
	}
}

// noise returns n lines that compress badly.
func noise(n, width int) string {
	r := rand.New(rand.NewSource(1))
	raw := make([]byte, width*3/4)
	var b strings.Builder
	for range n {
		_, _ = r.Read(raw)
		b.WriteString(base64.StdEncoding.EncodeToString(raw) + "\n")
	}
	return b.String()
}

func TestATranscriptTooBigForAConfigMapIsCutAtAWholeLine(t *testing.T) {
	log := noise(1000, 4000) // about 4 MB, 3 MB compressed
	s, kube := transcripts(claudeLog(log), runPod())
	save(t, s)

	cm := saved(t, kube)
	size := len(cm.BinaryData["transcript.jsonl.gz"])
	if size > 900<<10 || size < 700<<10 {
		t.Errorf("saved %d bytes, want close to 900 KiB and not over", size)
	}
	got := unzip(t, cm)
	if !strings.HasPrefix(log, got) || !strings.HasSuffix(got, "\n") {
		t.Error("the transcript is not the log's start, cut at a whole line")
	}
	if cm.Annotations["orthanc.dev/transcript-cut"] == "" {
		t.Error("nothing says the transcript was cut")
	}
}

func TestTheTranscriptLimitsOnRawInputCutAtAWholeLine(t *testing.T) {
	for name, tc := range map[string]struct {
		set  func(*runner.Transcripts)
		log  string
		want string
	}{
		"a line over the line limit": {func(s *runner.Transcripts) { s.MaxLine = 10 }, "one\n" + strings.Repeat("x", 11) + "\nthree\n", "one\n"},
		"a first line over it":       {func(s *runner.Transcripts) { s.MaxLine = 10 }, strings.Repeat("x", 11) + "\nthree\n", ""},
		"more input than the limit":  {func(s *runner.Transcripts) { s.MaxRaw = 9 }, "one\ntwo\nthree\n", "one\ntwo\n"},
	} {
		t.Run(name, func(t *testing.T) {
			s, kube := transcripts(claudeLog(tc.log), runPod())
			tc.set(s)
			save(t, s)
			cm := saved(t, kube)
			got := ""
			if len(cm.BinaryData) > 0 {
				got = unzip(t, cm)
			}
			if got != tc.want || cm.Annotations["orthanc.dev/transcript-cut"] == "" {
				t.Errorf("transcript = %q, annotations %v; want %q, marked as cut", got, cm.Annotations, tc.want)
			}
		})
	}
}

// An incompressible line too big to store must not take the lines before it
// along.
func TestALineTooBigToStoreKeepsTheLinesBeforeIt(t *testing.T) {
	s, kube := transcripts(claudeLog("one\ntwo\n"+noise(1, 2<<20)+"four\n"), runPod())
	save(t, s)
	cm := saved(t, kube)
	if got := unzip(t, cm); got != "one\ntwo\n" || cm.Annotations["orthanc.dev/transcript-cut"] == "" {
		t.Errorf("transcript is %d bytes, annotations %v; want the first two lines, marked as cut", len(got), cm.Annotations)
	}
}

func TestAnUnreadableLogIsRecordedWithTheReason(t *testing.T) {
	broken := func() io.ReadCloser {
		return io.NopCloser(io.MultiReader(strings.NewReader("one\ntwo\nthr"), errReader{}))
	}
	blocked := func() io.ReadCloser {
		r, w := io.Pipe()
		go func() { _, _ = w.Write([]byte("one\ntw")) }()
		return r
	}
	for name, tc := range map[string]struct {
		pods   []runtime.Object
		logs   logFunc
		reason string
		want   string
	}{
		"no pod":    {nil, claudeLog("x\n"), "no pod", ""},
		"no log":    {[]runtime.Object{runPod()}, func(context.Context, string, string) (io.ReadCloser, error) { return nil, stderrors.New("gone") }, "gone", ""},
		"cut short": {[]runtime.Object{runPod()}, func(context.Context, string, string) (io.ReadCloser, error) { return broken(), nil }, "connection reset", "one\ntwo\n"},
		"no answer": {[]runtime.Object{runPod()}, func(ctx context.Context, _, _ string) (io.ReadCloser, error) { <-ctx.Done(); return nil, ctx.Err() }, "20ms", ""},
		"too slow":  {[]runtime.Object{runPod()}, func(context.Context, string, string) (io.ReadCloser, error) { return blocked(), nil }, "20ms", "one\n"},
		"long error": {[]runtime.Object{runPod()}, func(context.Context, string, string) (io.ReadCloser, error) {
			return nil, stderrors.New(strings.Repeat("e", 300<<10))
		}, "eee", ""},
	} {
		t.Run(name, func(t *testing.T) {
			s, kube := transcripts(tc.logs, tc.pods...)
			s.ReadTimeout = time.Second
			if tc.reason == "20ms" {
				s.ReadTimeout = 20 * time.Millisecond
			}
			save(t, s)
			cm := saved(t, kube)
			if got := cm.Annotations["orthanc.dev/transcript-error"]; !strings.Contains(got, tc.reason) || len(got) > 2000 {
				t.Errorf("reason = %.200q, want it short and to name %q", got, tc.reason)
			}
			got := ""
			if len(cm.BinaryData) > 0 {
				got = unzip(t, cm)
			}
			if got != tc.want {
				t.Errorf("kept %q, want %q", got, tc.want)
			}
		})
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, stderrors.New("connection reset") }

// A shutdown is not a reason a log can't be read: recording it would keep the
// next controller from saving the whole transcript.
func TestAShutdownRecordsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s, kube := transcripts(logFunc(func(ctx context.Context, _, _ string) (io.ReadCloser, error) {
		cancel()
		return nil, ctx.Err()
	}), runPod())
	if err := s.Save(ctx, finishedRun(), 3); !stderrors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want canceled", err)
	}
	if l, _ := kube.CoreV1().ConfigMaps("orthanc").List(context.Background(), metav1.ListOptions{}); len(l.Items) != 0 {
		t.Errorf("recorded %v", l.Items[0].Annotations)
	}
}

func TestListingTranscriptsAsksForMetadataOnly(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"kind":"PartialObjectMetadataList","apiVersion":"meta.k8s.io/v1","metadata":{},"items":[
			{"metadata":{"name":"a","uid":"u1","labels":{"orthanc.dev/owner":"petebeegle-lab","orthanc.dev/repo":"orthanc","orthanc.dev/issue":"7","orthanc.dev/run":"abc123"},"annotations":{"orthanc.dev/lane-name":"Plan Review","orthanc.dev/branch":"orthanc/7-add-thing","orthanc.dev/started":"2026-12-26T10:00:00Z"}}},
			{"metadata":{"name":"b","uid":"u2","labels":{"orthanc.dev/owner":"someone-else","orthanc.dev/repo":"orthanc","orthanc.dev/issue":"8","orthanc.dev/run":"def456"}}}]}`)
	}))
	defer srv.Close()
	meta, err := metadata.NewForConfig(&rest.Config{Host: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	s := &runner.Transcripts{Meta: meta, Namespace: "orthanc"}
	// GitHub logins ignore case, so the owner in the Helm values may differ.
	list, err := s.List(context.Background(), "PeteBeegle-Lab", 3)
	if err != nil {
		t.Fatal(err)
	}
	want := runner.Transcript{Name: "a", UID: "u1", Repo: "petebeegle-lab/orthanc", Issue: 7, Run: "abc123",
		Lane: lane.PlanReview, Branch: "orthanc/7-add-thing", Started: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)}
	if len(list) != 1 || list[0] != want {
		t.Errorf("list = %+v, want only %+v", list, want)
	}
	if got.URL.Path != "/api/v1/namespaces/orthanc/configmaps" {
		t.Errorf("path = %s", got.URL.Path)
	}
	if a := got.Header.Get("Accept"); !strings.Contains(a, "as=PartialObjectMetadataList") {
		t.Errorf("Accept = %q, want metadata only", a)
	}
	sel := got.URL.Query().Get("labelSelector")
	for _, l := range []string{"app.kubernetes.io/managed-by=orthanc", "orthanc.dev/kind=transcript", "orthanc.dev/project=3"} {
		if !strings.Contains(sel, l) {
			t.Errorf("selector = %q, want %s in it", sel, l)
		}
	}
}

func TestATranscriptIsDeletedByUID(t *testing.T) {
	s, kube := transcripts(claudeLog("a\n"), runPod())
	save(t, s)
	tr := runner.Transcript{Name: transcriptName, UID: "u1"}
	if err := s.Delete(context.Background(), tr); err != nil {
		t.Fatal(err)
	}
	acts := kube.Actions()
	del, ok := acts[len(acts)-1].(k8stesting.DeleteActionImpl)
	if !ok || del.Name != transcriptName || del.DeleteOptions.Preconditions == nil || *del.DeleteOptions.Preconditions.UID != "u1" {
		t.Errorf("last action = %+v, want a delete of UID u1", acts[len(acts)-1])
	}
	if err := s.Delete(context.Background(), tr); err != nil {
		t.Errorf("deleting one already gone: %v", err)
	}
}
