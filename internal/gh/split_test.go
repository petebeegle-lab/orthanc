package gh_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

func TestParentIssueReadsEverySubIssue(t *testing.T) {
	sub := func(n int, typename, login string) obj {
		return obj{"id": "I_" + login, "number": n, "createdAt": "2026-12-27T10:00:00Z", "author": obj{"__typename": typename, "login": login}}
	}
	page := func(next bool, nodes ...any) obj {
		return obj{"data": obj{"repository": obj{"id": "R_1", "issue": obj{
			"id": "I_7", "milestone": obj{"id": "MI_1"},
			"subIssues": obj{"nodes": nodes, "pageInfo": obj{"hasNextPage": next, "endCursor": "C1"}},
		}}}}
	}
	f := newFake(t)
	f.op("ParentIssue", func(vars map[string]any) any {
		if vars["owner"] != "o" || vars["name"] != "r" || vars["number"] != float64(7) {
			t.Errorf("vars = %v", vars)
		}
		if vars["after"] == nil {
			return page(true, sub(8, "Bot", "orthanc"))
		}
		if vars["after"] != "C1" {
			t.Errorf("after = %v", vars["after"])
		}
		return page(false, sub(9, "User", "someone"))
	})

	p, err := gh.NewClient(f.srv.Client(), f.srv.URL).ParentIssue(context.Background(), "o/r", 7)
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "I_7" || p.RepoID != "R_1" || p.MilestoneID != "MI_1" || len(p.SubIssues) != 2 {
		t.Fatalf("parent = %+v", p)
	}
	want := gh.SubIssue{ID: "I_orthanc", Number: 8, Author: gh.Account{Login: "orthanc", Bot: true}, CreatedAt: time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)}
	if p.SubIssues[0] != want {
		t.Errorf("sub-issue = %+v, want %+v", p.SubIssues[0], want)
	}
	if s := p.SubIssues[1]; s.Number != 9 || s.Author.Bot {
		t.Errorf("second sub-issue = %+v", s)
	}
}

func TestAParentIssueThatIsMissingIsAnError(t *testing.T) {
	f := newFake(t)
	f.op("ParentIssue", func(map[string]any) any {
		return obj{"data": obj{"repository": obj{"id": "R_1", "issue": nil}}}
	})
	if _, err := gh.NewClient(f.srv.Client(), f.srv.URL).ParentIssue(context.Background(), "o/r", 7); err == nil {
		t.Error("ParentIssue = nil error for an issue that isn't there")
	}
}

func TestCreateSubIssueSendsTheParentAndItsMilestone(t *testing.T) {
	for milestone, want := range map[string]any{"MI_1": "MI_1", "": nil} {
		f := newFake(t)
		f.op("CreateSubIssue", func(vars map[string]any) any {
			got, sent := vars["milestone"]
			if vars["repo"] != "R_1" || vars["parent"] != "I_7" || vars["title"] != "Part 1" || vars["body"] != "Do it." || !sent || got != want {
				t.Errorf("vars = %v, want milestone %v", vars, want)
			}
			return obj{"data": obj{"createIssue": obj{"issue": obj{"id": "I_8", "number": 8}}}}
		})
		id, n, err := gh.NewClient(f.srv.Client(), f.srv.URL).CreateSubIssue(context.Background(),
			gh.Parent{ID: "I_7", RepoID: "R_1", MilestoneID: milestone}, "Part 1", "Do it.")
		if err != nil || id != "I_8" || n != 8 {
			t.Errorf("CreateSubIssue = %q, %d, %v", id, n, err)
		}
	}
}

func TestAddCardReturnsTheCardsLane(t *testing.T) {
	for name, tc := range map[string]struct {
		status any
		want   string
	}{"a new card": {nil, ""}, "a card already there": {obj{"name": "Building"}, "Building"}} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.op("AddCard", func(vars map[string]any) any {
				if vars["project"] != "PVT_1" || vars["issue"] != "I_8" {
					t.Errorf("vars = %v", vars)
				}
				return obj{"data": obj{"addProjectV2ItemById": obj{"item": obj{"id": "PVTI_8", "fieldValueByName": tc.status}}}}
			})
			item, lane, err := gh.NewClient(f.srv.Client(), f.srv.URL).AddCard(context.Background(), "PVT_1", "I_8")
			if err != nil || item != "PVTI_8" || lane != tc.want {
				t.Errorf("AddCard = %q, %q, %v; want lane %q", item, lane, err, tc.want)
			}
		})
	}
}

func TestAGraphQLNotFoundIsToldFromOtherErrors(t *testing.T) {
	for typ, want := range map[string]bool{"NOT_FOUND": true, "FORBIDDEN": false} {
		f := newFake(t)
		f.op("AddCard", func(map[string]any) any {
			return obj{"data": nil, "errors": arr{obj{"type": typ, "message": "Could not resolve to a node"}}}
		})
		_, _, err := gh.NewClient(f.srv.Client(), f.srv.URL).AddCard(context.Background(), "PVT_1", "I_8")
		if err == nil || !contains(err.Error(), "Could not resolve") || gh.IsNotFound(err) != want {
			t.Errorf("%s: err = %v, IsNotFound = %v, want %v", typ, err, gh.IsNotFound(err), want)
		}
	}
}

// GraphQL reports a refusal in the body of a 200 answer.
func TestAGraphQLRefusalIsToldFromAnErrorThatCanPass(t *testing.T) {
	fail := func(typ, message string) obj { return obj{"type": typ, "message": message} }
	nothing := obj{"createIssue": nil, "addProjectV2ItemById": nil}
	for name, tc := range map[string]struct {
		data    any
		errs    arr
		refused bool
	}{
		"no permission":         {nothing, arr{fail("FORBIDDEN", "Resource not accessible by integration")}, true},
		"not found":             {nothing, arr{fail("NOT_FOUND", "Could not resolve to a node")}, true},
		"unprocessable":         {nothing, arr{fail("UNPROCESSABLE", "Title is too long")}, true},
		"two refusals":          {nothing, arr{fail("FORBIDDEN", "No"), fail("UNPROCESSABLE", "Title is too long")}, true},
		"no data at all":        {nil, arr{fail("FORBIDDEN", "No")}, true},
		"rate limited":          {nothing, arr{fail("RATE_LIMITED", "API rate limit exceeded")}, false},
		"too many new issues":   {nothing, arr{fail("UNPROCESSABLE", "was submitted too quickly")}, false},
		"secondary rate limit":  {nothing, arr{fail("FORBIDDEN", "You have exceeded a secondary Rate Limit.")}, false},
		"no type":               {nothing, arr{obj{"message": "Something went wrong"}}, false},
		"an unknown type":       {nothing, arr{fail("INTERNAL", "Something went wrong")}, false},
		"mixed with another":    {nothing, arr{fail("FORBIDDEN", "No"), fail("INTERNAL", "Something went wrong")}, false},
		"it may have been done": {obj{"createIssue": obj{"issue": nil}, "addProjectV2ItemById": obj{"item": nil}}, arr{fail("FORBIDDEN", "No")}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			answer := func(map[string]any) any { return obj{"data": tc.data, "errors": tc.errs} }
			f.op("CreateSubIssue", answer)
			f.op("AddCard", answer)
			c := gh.NewClient(f.srv.Client(), f.srv.URL)
			_, _, created := c.CreateSubIssue(context.Background(), gh.Parent{ID: "I_7", RepoID: "R_1"}, "Part 1", "Do it.")
			_, _, added := c.AddCard(context.Background(), "PVT_1", "I_8")
			for call, err := range map[string]error{"CreateSubIssue": created, "AddCard": added} {
				if err == nil || gh.IsRefused(err) != tc.refused {
					t.Errorf("%s: err = %v, IsRefused = %v, want %v", call, err, gh.IsRefused(err), tc.refused)
				}
			}
		})
	}
	for _, status := range []int{http.StatusForbidden, http.StatusBadGateway} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		defer srv.Close()
		if _, _, err := gh.NewClient(srv.Client(), srv.URL).AddCard(context.Background(), "PVT_1", "I_8"); err == nil || gh.IsRefused(err) {
			t.Errorf("HTTP %d: err = %v, want one that isn't a refusal", status, err)
		}
	}
}
