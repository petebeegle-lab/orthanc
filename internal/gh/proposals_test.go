package gh_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

func closedPull(n int, updated string) obj {
	return obj{
		"number": n, "state": "closed", "merged_at": "2026-12-30T10:00:00Z", "updated_at": updated, "body": "B",
		"user": obj{"login": "orthanc[bot]", "type": "Bot"},
		"head": obj{"ref": "orthanc/retro-r-7", "repo": obj{"full_name": "o/ctx"}},
	}
}

func TestClosedPRsReadsBackToATime(t *testing.T) {
	const path = "/repos/o/ctx/pulls"
	pages := 0
	f := newFake(t)
	f.route("GET "+path, func(w http.ResponseWriter, r *http.Request) {
		pages++
		q := r.URL.Query()
		if q.Get("state") != "closed" || q.Get("sort") != "updated" || q.Get("direction") != "desc" || q.Get("per_page") != "100" {
			t.Errorf("query = %s, want closed pull requests, latest update first, 100 a page", r.URL.RawQuery)
		}
		if q.Get("page") == "2" {
			gone := closedPull(3, "2026-12-30T11:00:00Z")
			gone["user"], gone["body"], gone["merged_at"] = nil, nil, nil
			gone["head"] = obj{"ref": "x", "repo": nil} // a deleted fork
			writeJSON(w, arr{gone})
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?%s&page=2>; rel="next"`, f.srv.URL, path, r.URL.RawQuery))
		writeJSON(w, arr{closedPull(5, "2026-12-30T13:00:00Z"), closedPull(4, "2026-12-30T12:00:00Z")})
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)

	all, err := c.ClosedPRs(context.Background(), "o/ctx", time.Time{})
	if err != nil || len(all) != 3 || pages != 2 {
		t.Fatalf("ClosedPRs = %+v, %v after %d pages; want 3 from 2", all, err, pages)
	}
	if p := all[0]; p.Number != 5 || !p.Merged || p.Author != (gh.Account{Login: "orthanc[bot]", Bot: true}) || p.Head != "orthanc/retro-r-7" || p.HeadRepo != "o/ctx" ||
		p.Body != "B" || !p.UpdatedAt.Equal(time.Date(2026, 12, 30, 13, 0, 0, 0, time.UTC)) {
		t.Errorf("first = %+v", p)
	}
	if p := all[2]; p.Merged || p.Author != (gh.Account{}) || p.HeadRepo != "" || p.Body != "" {
		t.Errorf("one with null fields = %+v", p)
	}

	// The time itself is included: two updates can fall in one second.
	pages = 0
	some, err := c.ClosedPRs(context.Background(), "o/ctx", time.Date(2026, 12, 30, 13, 0, 0, 0, time.UTC))
	if err != nil || len(some) != 1 || some[0].Number != 5 || pages != 1 {
		t.Errorf("ClosedPRs since #5's update = %+v, %v after %d pages; want #5 from 1", some, err, pages)
	}
}

func TestReadPRSaysWhoMergedIt(t *testing.T) {
	for want, by := range map[string]any{"petebeegle": obj{"login": "petebeegle", "type": "User"}, "": nil} {
		f := newFake(t)
		f.route("GET /repos/o/ctx/pulls/5", func(w http.ResponseWriter, _ *http.Request) {
			p := closedPull(5, "2026-12-30T13:00:00Z")
			p["merged_by"] = by
			writeJSON(w, p)
		})
		p, err := gh.NewClient(f.srv.Client(), f.srv.URL).ReadPR(context.Background(), "o/ctx", 5)
		if err != nil || p.Number != 5 || !p.Merged || p.MergedBy != want || p.Body != "B" {
			t.Errorf("ReadPR = %+v, %v; want merged by %q", p, err, want)
		}
	}
}

func TestCreateIssueSendsOnlyTheTitleAndBody(t *testing.T) {
	f := newFake(t)
	f.route("POST /repos/o/r/issues", func(w http.ResponseWriter, r *http.Request) {
		var got map[string]any
		_ = json.NewDecoder(r.Body).Decode(&got)
		if !reflect.DeepEqual(got, map[string]any{"title": "T", "body": "B"}) {
			t.Errorf("sent %v", got)
		}
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, obj{"number": 12, "node_id": "I_12", "id": 999})
	})
	id, n, err := gh.NewClient(f.srv.Client(), f.srv.URL).CreateIssue(context.Background(), "o/r", "T", "B")
	if err != nil || id != "I_12" || n != 12 {
		t.Errorf("CreateIssue = %q, %d, %v", id, n, err)
	}
}

func TestARefusedIssueIsToldFromARateLimit(t *testing.T) {
	for name, tc := range map[string]struct {
		status  int
		retry   string
		refused bool
	}{
		"issues are off": {http.StatusGone, "", true},
		"unprocessable":  {http.StatusUnprocessableEntity, "", true},
		"no permission":  {http.StatusForbidden, "", true},
		"rate limited":   {http.StatusForbidden, "60", false},
		"server error":   {http.StatusBadGateway, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.route("POST /repos/o/r/issues", func(w http.ResponseWriter, _ *http.Request) {
				if tc.retry != "" {
					w.Header().Set("Retry-After", tc.retry)
				}
				w.WriteHeader(tc.status)
			})
			_, _, err := gh.NewClient(f.srv.Client(), f.srv.URL).CreateIssue(context.Background(), "o/r", "T", "B")
			if err == nil || gh.IsRefused(err) != tc.refused {
				t.Errorf("err = %v, IsRefused = %v, want %v", err, gh.IsRefused(err), tc.refused)
			}
		})
	}
}

func TestNewestIssueIsTheHighestNumberInUse(t *testing.T) {
	for want, page := range map[int]arr{0: {}, 31: {obj{"number": 31, "pull_request": obj{}}}} {
		f := newFake(t)
		f.route("GET /repos/o/r/issues", func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if q.Get("state") != "all" || q.Get("sort") != "created" || q.Get("direction") != "desc" {
				t.Errorf("query = %s, want the newest of all issues", r.URL.RawQuery)
			}
			writeJSON(w, page)
		})
		if n, err := gh.NewClient(f.srv.Client(), f.srv.URL).NewestIssue(context.Background(), "o/r"); err != nil || n != want {
			t.Errorf("NewestIssue = %d, %v; want %d", n, err, want)
		}
	}
}

func TestIssuesAfterStopsAtTheNumber(t *testing.T) {
	issue := func(n int, typename string, parent any) obj {
		return obj{"id": fmt.Sprintf("I_%d", n), "number": n, "author": obj{"__typename": typename, "login": "orthanc"}, "parent": parent}
	}
	pages := 0
	f := newFake(t)
	f.op("IssuesAfter", func(vars map[string]any) any {
		pages++
		if vars["owner"] != "o" || vars["name"] != "r" {
			t.Errorf("vars = %v", vars)
		}
		nodes := arr{issue(14, "Bot", nil), issue(13, "Bot", obj{"number": 7})}
		if vars["after"] != nil {
			ghost := issue(12, "User", nil)
			ghost["author"] = nil
			nodes = arr{ghost, issue(10, "Bot", nil)}
		}
		return obj{"data": obj{"repository": obj{"issues": obj{"nodes": nodes, "pageInfo": obj{"hasNextPage": true, "endCursor": "C"}}}}}
	})
	got, err := gh.NewClient(f.srv.Client(), f.srv.URL).IssuesAfter(context.Background(), "o/r", 10)
	want := []gh.NewIssue{
		{ID: "I_12", Number: 12},
		{ID: "I_13", Number: 13, Author: gh.Account{Login: "orthanc", Bot: true}, HasParent: true},
		{ID: "I_14", Number: 14, Author: gh.Account{Login: "orthanc", Bot: true}},
	}
	if err != nil || pages != 2 || !reflect.DeepEqual(got, want) {
		t.Errorf("IssuesAfter = %+v, %v after %d pages; want %+v after 2", got, err, pages, want)
	}
}

func TestParentOfCountsOnlyTheSameRepository(t *testing.T) {
	parent := func(repo string) obj { return obj{"number": 7, "repository": obj{"nameWithOwner": repo}} }
	for name, tc := range map[string]struct {
		issue any
		want  int
		err   bool
	}{
		"none":              {obj{"parent": nil}, 0, false},
		"here":              {obj{"parent": parent("O/R")}, 7, false},
		"in another repo":   {obj{"parent": parent("o/other")}, 0, false},
		"the issue is gone": {nil, 0, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.op("ParentOf", func(vars map[string]any) any {
				if vars["number"] != float64(9) {
					t.Errorf("vars = %v", vars)
				}
				return obj{"data": obj{"repository": obj{"issue": tc.issue}}}
			})
			n, err := gh.NewClient(f.srv.Client(), f.srv.URL).ParentOf(context.Background(), "o/r", 9)
			if n != tc.want || (err != nil) != tc.err {
				t.Errorf("ParentOf = %d, %v; want %d, error %v", n, err, tc.want, tc.err)
			}
		})
	}
}
