package gh_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

func TestCreateAndUpdateComment(t *testing.T) {
	f := newFake(t)
	var posted, patched map[string]string
	f.route("POST /repos/petebeegle-lab/orthanc/issues/7/comments", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&posted)
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, obj{"id": 555})
	})
	f.route("PATCH /repos/petebeegle-lab/orthanc/issues/comments/555", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&patched)
		writeJSON(w, obj{"id": 555})
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)
	ctx := context.Background()

	id, err := c.CreateComment(ctx, "petebeegle-lab/orthanc", 7, "hello")
	if err != nil || id != 555 || posted["body"] != "hello" {
		t.Fatalf("CreateComment = %d, %v; body %q", id, err, posted["body"])
	}
	if err := c.UpdateComment(ctx, "petebeegle-lab/orthanc", 555, "edited"); err != nil || patched["body"] != "edited" {
		t.Errorf("UpdateComment = %v; body %q", err, patched["body"])
	}
}

func TestDefaultBranch(t *testing.T) {
	f := newFake(t)
	f.route("GET /repos/petebeegle-lab/orthanc", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, obj{"default_branch": "main"})
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)
	b, err := c.DefaultBranch(context.Background(), "petebeegle-lab/orthanc")
	if err != nil || b != "main" {
		t.Errorf("DefaultBranch = %q, %v", b, err)
	}
}

func TestFindPRByHeadBranch(t *testing.T) {
	f := newFake(t)
	f.route("GET /repos/petebeegle-lab/orthanc/pulls", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("head") != "petebeegle-lab:orthanc/7-add-thing" || q.Get("state") != "all" {
			t.Errorf("query = %v", q)
		}
		writeJSON(w, arr{obj{"number": 21, "state": "open", "merged_at": nil, "html_url": "https://github.com/x/pull/21"}})
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)

	pr, err := c.FindPR(context.Background(), "petebeegle-lab/orthanc", "orthanc/7-add-thing")
	if err != nil || pr == nil || pr.Number != 21 || pr.State != "open" || pr.Merged || pr.URL != "https://github.com/x/pull/21" {
		t.Errorf("FindPR = %+v, %v", pr, err)
	}
}

func TestFindPRWhenThereIsNone(t *testing.T) {
	f := newFake(t)
	f.route("GET /repos/petebeegle-lab/orthanc/pulls", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, arr{}) })
	c := gh.NewClient(f.srv.Client(), f.srv.URL)
	pr, err := c.FindPR(context.Background(), "petebeegle-lab/orthanc", "orthanc/7-x")
	if err != nil || pr != nil {
		t.Errorf("FindPR = %+v, %v; want nil, nil", pr, err)
	}
}

// FindPR returns only the newest, so a later closed pull request would hide a
// merged one.
func TestFindPRsReturnsEveryPullRequestOfABranch(t *testing.T) {
	f := newFake(t)
	var queries []url.Values
	f.route("GET /repos/petebeegle-lab/lab/pulls", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		queries = append(queries, q)
		if q.Get("page") == "2" {
			writeJSON(w, arr{obj{"number": 21, "state": "closed", "merged_at": "2026-12-19T10:00:00Z", "html_url": "https://github.com/x/pull/21",
				"user": obj{"login": "orthanc[bot]"}, "body": "Closes #7", "created_at": "2026-12-18T10:00:00Z"}})
			return
		}
		q.Set("page", "2")
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?%s>; rel="next"`, f.srv.URL, r.URL.Path, q.Encode()))
		writeJSON(w, arr{obj{"number": 30, "state": "closed", "merged_at": nil, "html_url": "https://github.com/x/pull/30"}})
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)

	prs, err := c.FindPRs(context.Background(), "petebeegle-lab/lab", "orthanc/7-retro")
	want := []gh.PR{
		{Number: 30, State: "closed", URL: "https://github.com/x/pull/30"},
		{Number: 21, State: "closed", Merged: true, URL: "https://github.com/x/pull/21",
			Author: gh.Account{Login: "orthanc[bot]"}, Body: "Closes #7", CreatedAt: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)},
	}
	if err != nil || !slices.Equal(prs, want) {
		t.Errorf("FindPRs = %+v, %v; want %+v", prs, err, want)
	}
	if len(queries) != 2 {
		t.Fatalf("made %d requests, want one per page", len(queries))
	}
	if q := queries[0]; q.Get("head") != "petebeegle-lab:orthanc/7-retro" || q.Get("state") != "all" || q.Get("per_page") != "100" {
		t.Errorf("query = %v", q)
	}
}

func TestFindPRsWhenThereAreNone(t *testing.T) {
	f := newFake(t)
	f.route("GET /repos/petebeegle-lab/lab/pulls", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, arr{}) })
	prs, err := gh.NewClient(f.srv.Client(), f.srv.URL).FindPRs(context.Background(), "petebeegle-lab/lab", "orthanc/7-x")
	if err != nil || len(prs) != 0 {
		t.Errorf("FindPRs = %+v, %v; want none", prs, err)
	}
}

func TestCreatePR(t *testing.T) {
	f := newFake(t)
	var got map[string]any
	f.route("POST /repos/petebeegle-lab/orthanc/pulls", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, obj{"number": 22, "state": "open", "html_url": "https://github.com/x/pull/22"})
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)

	pr, err := c.CreatePR(context.Background(), "petebeegle-lab/orthanc", gh.NewPR{Title: "feat: thing", Head: "orthanc/7-x", Base: "main", Body: "Closes #7"})
	if err != nil || pr.Number != 22 {
		t.Fatalf("CreatePR = %+v, %v", pr, err)
	}
	if got["title"] != "feat: thing" || got["head"] != "orthanc/7-x" || got["base"] != "main" || got["body"] != "Closes #7" {
		t.Errorf("request = %v", got)
	}
}

func TestUpdatePRSendsOnlyTheDescription(t *testing.T) {
	f := newFake(t)
	var sent map[string]any
	f.route("PATCH /repos/petebeegle-lab/orthanc/pulls/21", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&sent)
		writeJSON(w, obj{"number": 21})
	})
	f.route("PATCH /repos/petebeegle-lab/orthanc/pulls/22", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		writeJSON(w, obj{"message": "Resource not accessible by integration"})
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)

	if err := c.UpdatePR(t.Context(), "petebeegle-lab/orthanc", 21, "new text"); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent["body"] != "new text" {
		t.Errorf("sent %v, want only the body", sent)
	}
	if err := c.UpdatePR(t.Context(), "petebeegle-lab/orthanc", 22, "x"); !gh.IsRefused(err) {
		t.Errorf("a 403 gave %v, want a refusal", err)
	}
}
