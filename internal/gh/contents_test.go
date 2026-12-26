package gh_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

func TestHeadSHAUsesConditionalRequests(t *testing.T) {
	var gotINM []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/commits/main" || r.Header.Get("Accept") != "application/vnd.github.sha" {
			t.Errorf("request %s Accept=%q", r.URL.Path, r.Header.Get("Accept"))
		}
		inm := r.Header.Get("If-None-Match")
		gotINM = append(gotINM, inm)
		if inm == `"etag1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"etag1"`)
		_, _ = w.Write([]byte("abc123\n"))
	}))
	defer srv.Close()
	c := gh.NewClient(srv.Client(), srv.URL)

	for i := range 2 {
		sha, err := c.HeadSHA(context.Background(), "o/r", "main")
		if err != nil || sha != "abc123" {
			t.Fatalf("call %d: sha = %q, %v", i, sha, err)
		}
	}
	if len(gotINM) != 2 || gotINM[0] != "" || gotINM[1] != `"etag1"` {
		t.Errorf("If-None-Match sent = %q", gotINM)
	}
}

func TestHeadSHAError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
	}))
	defer srv.Close()
	c := gh.NewClient(srv.Client(), srv.URL)
	if _, err := c.HeadSHA(context.Background(), "o/r", "main"); !gh.IsNotFound(err) {
		t.Errorf("err = %v, want a 404", err)
	}
}

func TestFileAt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "application/vnd.github.raw" || r.URL.Query().Get("ref") != "abc" {
			t.Errorf("request %s Accept=%q", r.URL.String(), r.Header.Get("Accept"))
		}
		switch r.URL.Path {
		case "/repos/o/r/contents/.github/orthanc.yaml":
			_, _ = w.Write([]byte("lanes: {}\n"))
		case "/repos/o/r/contents/dir/with space.md":
			_, _ = w.Write([]byte("spaced"))
		default:
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := gh.NewClient(srv.Client(), srv.URL)
	ctx := context.Background()

	b, ok, err := c.FileAt(ctx, "o/r", "abc", ".github/orthanc.yaml")
	if err != nil || !ok || string(b) != "lanes: {}\n" {
		t.Errorf("FileAt = %q, %v, %v", b, ok, err)
	}
	b, ok, err = c.FileAt(ctx, "o/r", "abc", "dir/with space.md")
	if err != nil || !ok || string(b) != "spaced" {
		t.Errorf("FileAt escaped = %q, %v, %v", b, ok, err)
	}
	b, ok, err = c.FileAt(ctx, "o/r", "abc", "missing.md")
	if err != nil || ok || b != nil {
		t.Errorf("missing = %q, %v, %v", b, ok, err)
	}
}

func TestFileAtTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 300<<10)))
	}))
	defer srv.Close()
	c := gh.NewClient(srv.Client(), srv.URL)
	if _, _, err := c.FileAt(context.Background(), "o/r", "abc", "big.md"); !errors.Is(err, gh.ErrTooLarge) {
		t.Errorf("err = %v, want ErrTooLarge", err)
	}
}

// An outage with a long error page must stay an outage: it says nothing about
// the file.
func TestFileAtLongErrorPageIsNotTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(strings.Repeat("x", 300<<10)))
	}))
	defer srv.Close()
	c := gh.NewClient(srv.Client(), srv.URL)
	_, _, err := c.FileAt(context.Background(), "o/r", "abc", "a.md")
	var he *gh.HTTPError
	if !errors.As(err, &he) || he.Status != http.StatusBadGateway || errors.Is(err, gh.ErrTooLarge) {
		t.Errorf("err = %v, want the 502", err)
	}
}

func TestFileAtDirectory(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// GitHub ignores the raw media type for a directory and lists it.
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`[{"name":"a.md"}]`))
	}))
	defer srv.Close()
	c := gh.NewClient(srv.Client(), srv.URL)
	if _, _, err := c.FileAt(context.Background(), "o/r", "abc", "docs"); !errors.Is(err, gh.ErrNotFile) {
		t.Errorf("err = %v, want ErrNotFile", err)
	}
}

func TestTree(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/git/trees/abc" || r.URL.Query().Get("recursive") != "1" {
			t.Errorf("request %s", r.URL.String())
		}
		_, _ = w.Write([]byte(`{"truncated":false,"tree":[
			{"path":"AGENTS.md","mode":"100644","type":"blob","size":12},
			{"path":"skills","mode":"040000","type":"tree"},
			{"path":"skills/a/run.sh","mode":"100755","type":"blob","size":3}]}`))
	}))
	defer srv.Close()
	c := gh.NewClient(srv.Client(), srv.URL)

	got, err := c.Tree(context.Background(), "o/r", "abc")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != (gh.TreeEntry{Path: "AGENTS.md", Mode: "100644", Type: "blob", Size: 12}) || got[2].Mode != "100755" {
		t.Errorf("entries = %+v", got)
	}
}

func TestTreeErrors(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"truncated": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"truncated":true,"tree":[]}`)) },
		"status": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"message":"nope"}`, http.StatusForbidden)
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(h)
			defer srv.Close()
			if _, err := gh.NewClient(srv.Client(), srv.URL).Tree(context.Background(), "o/r", "abc"); err == nil {
				t.Error("want an error")
			}
		})
	}
}
