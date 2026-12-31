package gh_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// fakeGitHub serves GraphQL operations by name and REST routes by
// "METHOD /path". It records every GraphQL request for assertions.
type fakeGitHub struct {
	t       *testing.T
	srv     *httptest.Server
	mu      sync.Mutex
	ops     map[string]func(vars map[string]any) any
	rest    map[string]http.HandlerFunc
	calls   []gqlCall
	headers []http.Header
}

type gqlCall struct {
	Op    string
	Query string
	Vars  map[string]any
}

func newFake(t *testing.T) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{t: t, ops: map[string]func(map[string]any) any{}, rest: map[string]http.HandlerFunc{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

// op registers a GraphQL operation. The handler returns the full response
// body (with "data" and/or "errors").
func (f *fakeGitHub) op(name string, h func(vars map[string]any) any) { f.ops[name] = h }

func (f *fakeGitHub) route(methodPath string, h http.HandlerFunc) { f.rest[methodPath] = h }

func (f *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.headers = append(f.headers, r.Header.Clone())
	f.mu.Unlock()
	if r.Method == http.MethodPost && r.URL.Path == "/graphql" {
		var req struct {
			Query         string         `json:"query"`
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &req); err != nil {
			f.t.Errorf("bad GraphQL request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.calls = append(f.calls, gqlCall{Op: req.OperationName, Query: req.Query, Vars: req.Variables})
		f.mu.Unlock()
		h, ok := f.ops[req.OperationName]
		if !ok {
			f.t.Errorf("unexpected GraphQL operation %q", req.OperationName)
			http.Error(w, "unknown op", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(h(req.Variables))
		return
	}
	h, ok := f.rest[r.Method+" "+r.URL.Path]
	if !ok {
		f.t.Errorf("unexpected REST call %s %s", r.Method, r.URL.String())
		http.NotFound(w, r)
		return
	}
	h(w, r)
}

func (f *fakeGitHub) callsTo(op string) []gqlCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []gqlCall
	for _, c := range f.calls {
		if c.Op == op {
			out = append(out, c)
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// obj is shorthand for building JSON responses.
type obj = map[string]any
type arr = []any
