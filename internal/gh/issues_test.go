package gh_test

import (
	"context"
	"errors"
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
	if is := got[0]; is.Number != 10 || is.Title != "An issue" || is.Body != "Do it." || is.Author.Login != "petebeegle" || is.Repo != "petebeegle-lab/orthanc" || is.State != "OPEN" {
		t.Errorf("first issue = %+v", is)
	}
	if is := got[1]; is.Number != 12 || is.Body != "" || is.Author != (gh.Account{}) {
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
	want := []gh.Milestone{{Title: "v1", Description: "The first release.", Author: gh.Account{Login: "petebeegle"}}, {Title: "Later", Author: gh.Account{Login: "stranger"}}}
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

func TestIssueReadsOneIssueAsItIsNow(t *testing.T) {
	const here = "https://api.github.com/repos/O/R" // GitHub's spelling can differ from the caller's
	for name, tc := range map[string]struct {
		answer obj
		want   gh.Issue
	}{
		"open": {
			obj{"number": 12, "title": "A", "body": "Do it.", "state": "open", "state_reason": nil, "repository_url": here, "user": obj{"login": "petebeegle", "type": "User"}},
			gh.Issue{Repo: "o/r", Number: 12, Title: "A", Body: "Do it.", Author: gh.Account{Login: "petebeegle"}, State: "OPEN"},
		},
		"closed as completed, by a bot": {
			obj{"number": 12, "title": "A", "body": nil, "state": "closed", "state_reason": "completed", "repository_url": here, "user": obj{"login": "orthanc[bot]", "type": "Bot"}},
			gh.Issue{Repo: "o/r", Number: 12, Title: "A", Author: gh.Account{Login: "orthanc[bot]", Bot: true}, State: "CLOSED", CloseReason: "COMPLETED"},
		},
		"closed as not planned, author deleted": {
			obj{"number": 12, "title": "A", "body": "x", "state": "closed", "state_reason": "not_planned", "repository_url": here, "user": nil},
			gh.Issue{Repo: "o/r", Number: 12, Title: "A", Body: "x", State: "CLOSED", CloseReason: "NOT_PLANNED"},
		},
		"reopened": {
			obj{"number": 12, "title": "A", "body": "x", "state": "open", "state_reason": "reopened", "repository_url": here, "user": nil},
			gh.Issue{Repo: "o/r", Number: 12, Title: "A", Body: "x", State: "OPEN"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.route("GET /repos/o/r/issues/12", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, tc.answer) })
			got, err := gh.NewClient(f.srv.Client(), f.srv.URL).Issue(context.Background(), "o/r", 12)
			if err != nil || got != tc.want {
				t.Errorf("Issue = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

// GitHub answers 410 for a deleted issue, and redirects a transferred one to its
// new repository, which the App may not be able to see.
func TestAnIssueThatLeftTheRepositoryIsGone(t *testing.T) {
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			writeJSON(w, obj{"message": "no"})
		}
	}
	moved := func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/repositories/99/issues/3", http.StatusMovedPermanently)
	}
	for name, tc := range map[string]struct {
		first, second http.HandlerFunc
		gone          bool
	}{
		"deleted":   {status(410), nil, true},
		"not found": {status(404), nil, true},
		"transferred": {moved, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, obj{"number": 3, "title": "Elsewhere", "state": "open", "repository_url": "https://api.github.com/repos/o/other"})
		}, true},
		"transferred out of sight": {moved, status(404), true},
		"no permission":            {status(403), nil, false},
		"a server error":           {status(502), nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.route("GET /repos/o/r/issues/12", tc.first)
			if tc.second != nil {
				f.route("GET /repositories/99/issues/3", tc.second)
			}
			got, err := gh.NewClient(f.srv.Client(), f.srv.URL).Issue(context.Background(), "o/r", 12)
			if err == nil || errors.Is(err, gh.ErrGone) != tc.gone {
				t.Errorf("Issue = %+v, %v; want an error, gone = %v", got, err, tc.gone)
			}
		})
	}
}
