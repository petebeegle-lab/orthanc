package cli

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/metrics"
)

func TestTheMetricsServerAnswersMetricsAndHealthz(t *testing.T) {
	rec := metrics.NewRecorder()
	rec.Queued(lane.Building, time.Minute)
	srv := httptest.NewServer(metricsHandler(rec.Registry))
	defer srv.Close()

	get := func(path string) (int, string, string) {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Content-Type"), string(b)
	}
	code, ct, body := get("/metrics")
	if code != 200 || !strings.HasPrefix(ct, "text/plain; version=0.0.4") || !strings.Contains(body, `orthanc_run_queue_seconds_count{lane="building"} 1`) {
		t.Errorf("/metrics = %d %q\n%s", code, ct, body)
	}
	if code, _, _ := get("/healthz"); code != 200 {
		t.Errorf("/healthz = %d", code)
	}
	if code, _, _ := get("/other"); code != 404 {
		t.Errorf("/other = %d, want 404", code)
	}
}

func TestServeMetricsStopsWithItsContext(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveMetrics(ctx, ln, metricsHandler(metrics.NewRegistry())) }()
	resp, err := http.Get("http://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serveMetrics = %v after cancel", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the metrics server did not stop")
	}
}
