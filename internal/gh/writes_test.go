package gh_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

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
