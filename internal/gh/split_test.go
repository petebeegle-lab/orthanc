package gh_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

func TestReadBoardSaysWhichIssuesABotWrote(t *testing.T) {
	bot, person := issueItem("I1", "Ready", 10, arr{}), issueItem("I2", "Ready", 11, arr{})
	bot["content"].(obj)["author"] = obj{"__typename": "Bot", "login": "orthanc"}
	person["content"].(obj)["author"] = obj{"__typename": "User", "login": "orthanc"}
	f := newFake(t)
	f.op("ReadBoard", func(map[string]any) any { return boardPage(arr{bot, person}, false, "") })

	b, err := gh.NewClient(f.srv.Client(), f.srv.URL).ReadBoard(context.Background(), "o", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !b.Cards[0].Issue.Author.Bot || b.Cards[1].Issue.Author.Bot {
		t.Errorf("authors = %+v, %+v; want only the first a bot", b.Cards[0].Issue.Author, b.Cards[1].Issue.Author)
	}
}

func TestOpenIssuesSaysWhichIssuesABotWrote(t *testing.T) {
	f := newFake(t)
	f.route("GET /repos/o/r/issues", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, arr{
			obj{"number": 1, "state": "open", "user": obj{"login": "orthanc[bot]", "type": "Bot"}},
			obj{"number": 2, "state": "open", "user": obj{"login": "orthanc", "type": "User"}},
			obj{"number": 3, "state": "open", "user": nil},
		})
	})
	got, err := gh.NewClient(f.srv.Client(), f.srv.URL).OpenIssues(context.Background(), "o/r")
	if err != nil || len(got) != 3 {
		t.Fatalf("OpenIssues = %+v, %v", got, err)
	}
	if !got[0].Author.Bot || got[1].Author.Bot || got[2].Author.Bot {
		t.Errorf("issues = %+v, want only #1 by a bot", got)
	}
}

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
