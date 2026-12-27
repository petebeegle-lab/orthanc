package gh_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

func TestOpenIssuesFollowsPagesAndDropsPullRequests(t *testing.T) {
	const path = "/repos/petebeegle-lab/orthanc/issues"
	f := newFake(t)
	f.route("GET "+path, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") != "open" || q.Get("per_page") != "100" {
			t.Errorf("query = %s, want open issues, 100 a page", r.URL.RawQuery)
		}
		if q.Get("page") == "2" {
			writeJSON(w, arr{
				obj{"number": 12, "title": "No body", "body": nil, "state": "open", "user": nil},
			})
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?state=open&per_page=100&page=2>; rel="next"`, f.srv.URL, path))
		writeJSON(w, arr{
			obj{"number": 10, "title": "An issue", "body": "Do it.", "state": "open", "user": obj{"login": "petebeegle"}},
			obj{"number": 11, "title": "A pull request", "body": "x", "state": "open", "user": obj{"login": "petebeegle"}, "pull_request": obj{"url": "https://example/pulls/11"}},
		})
	})

	got, err := gh.NewClient(f.srv.Client(), f.srv.URL).OpenIssues(context.Background(), "petebeegle-lab/orthanc")
	if err != nil {
		t.Fatalf("OpenIssues: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("issues = %+v, want #10 and #12", got)
	}
	if is := got[0]; is.Number != 10 || is.Title != "An issue" || is.Body != "Do it." || is.Author != "petebeegle" || is.Repo != "petebeegle-lab/orthanc" || is.State != "OPEN" {
		t.Errorf("first issue = %+v", is)
	}
	if is := got[1]; is.Number != 12 || is.Body != "" || is.Author != "" {
		t.Errorf("an issue with no body or author = %+v", is)
	}
}

func TestOpenMilestonesFollowsPages(t *testing.T) {
	const path = "/repos/petebeegle-lab/orthanc/milestones"
	f := newFake(t)
	f.route("GET "+path, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("state") != "open" {
			t.Errorf("query = %s, want open milestones", r.URL.RawQuery)
		}
		if r.URL.Query().Get("page") == "2" {
			writeJSON(w, arr{obj{"number": 2, "title": "Later", "description": nil, "creator": obj{"login": "stranger"}}})
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?state=open&per_page=100&page=2>; rel="next"`, f.srv.URL, path))
		writeJSON(w, arr{obj{"number": 1, "title": "v1", "description": "The first release.", "creator": obj{"login": "petebeegle"}}})
	})

	got, err := gh.NewClient(f.srv.Client(), f.srv.URL).OpenMilestones(context.Background(), "petebeegle-lab/orthanc")
	want := []gh.Milestone{{Title: "v1", Description: "The first release.", Author: "petebeegle"}, {Title: "Later", Author: "stranger"}}
	if err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("milestones = %+v, %v; want %+v", got, err, want)
	}
}

func TestIssueAndMilestoneErrorsAreReturned(t *testing.T) {
	f := newFake(t)
	fail := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }
	f.route("GET /repos/o/r/issues", fail)
	f.route("GET /repos/o/r/milestones", fail)
	c := gh.NewClient(f.srv.Client(), f.srv.URL)

	if _, err := c.OpenIssues(context.Background(), "o/r"); err == nil || !contains(err.Error(), "502") {
		t.Errorf("OpenIssues err = %v", err)
	}
	if _, err := c.OpenMilestones(context.Background(), "o/r"); err == nil || !contains(err.Error(), "502") {
		t.Errorf("OpenMilestones err = %v", err)
	}
}
