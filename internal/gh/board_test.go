package gh_test

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

func issueItem(id string, status any, number int, timeline arr) obj {
	var fv any
	if status != nil {
		fv = obj{"name": status, "optionId": "opt-" + status.(string)}
	}
	return obj{
		"id":               id,
		"fieldValueByName": fv,
		"content": obj{
			"__typename": "Issue",
			"number":     number,
			"title":      "Issue " + id,
			"body":       "Body " + id,
			"state":      "OPEN",
			"author":     obj{"login": "petebeegle"},
			"repository": obj{"nameWithOwner": "petebeegle-lab/orthanc"},
			"comments": obj{"totalCount": 2, "nodes": arr{
				obj{"databaseId": 77, "createdAt": "2026-12-19T10:00:00Z", "author": obj{"login": "stranger"}},
			}},
			"timelineItems": obj{"nodes": timeline},
		},
	}
}

// boardPage is one page of a board whose items all fit on it.
func boardPage(items arr, hasNext bool, cursor string) obj {
	return boardPageOf(len(items), items, hasNext, cursor)
}

// boardPageOf is one page of a board that GitHub says holds total items.
func boardPageOf(total int, items arr, hasNext bool, cursor string) obj {
	return obj{"data": obj{"organization": obj{"projectV2": obj{
		"id":    "PVT_1",
		"title": "orthanc",
		"field": obj{"id": "FIELD_STATUS", "options": arr{
			obj{"id": "o1", "name": "Ready", "color": "BLUE", "description": "Start here"},
			obj{"id": "o2", "name": "Done", "color": "GREEN", "description": ""},
		}},
		"items": obj{"totalCount": total, "nodes": items, "pageInfo": obj{"hasNextPage": hasNext, "endCursor": cursor}},
	}}}}
}

func TestReadBoardPaginatesAndMapsCards(t *testing.T) {
	f := newFake(t)
	f.op("ReadBoard", func(vars map[string]any) any {
		if vars["owner"] != "petebeegle-lab" || vars["number"] != float64(1) {
			t.Errorf("vars = %v", vars)
		}
		if vars["after"] == nil {
			return boardPage(arr{
				issueItem("I1", "Ready", 10, arr{
					obj{"actor": obj{"login": "someone"}, "createdAt": "2026-12-19T08:00:00Z", "previousStatus": "Backlog", "status": "Ready", "wasAutomated": false, "project": obj{"id": "PVT_OTHER"}},
					obj{"actor": obj{"login": "petebeegle"}, "createdAt": "2026-12-19T09:00:00Z", "previousStatus": "Backlog", "status": "Ready", "wasAutomated": false, "project": obj{"id": "PVT_1"}},
				}),
				obj{"id": "DRAFT", "fieldValueByName": nil, "content": obj{"__typename": "DraftIssue"}},
			}, true, "CURSOR1")
		}
		if vars["after"] != "CURSOR1" {
			t.Errorf("after = %v, want CURSOR1", vars["after"])
		}
		return boardPage(arr{issueItem("I2", nil, 11, arr{})}, false, "")
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)

	b, err := c.ReadBoard(context.Background(), "petebeegle-lab", 1)
	if err != nil {
		t.Fatalf("ReadBoard: %v", err)
	}
	if b.ID != "PVT_1" || b.Status.ID != "FIELD_STATUS" || len(b.Status.Options) != 2 {
		t.Fatalf("board = %+v", b)
	}
	if o := b.Status.Options[0]; o.ID != "o1" || o.Name != "Ready" || o.Color != "BLUE" || o.Description != "Start here" {
		t.Errorf("option = %+v", o)
	}
	if len(b.Cards) != 2 {
		t.Fatalf("got %d cards, want 2 (draft skipped)", len(b.Cards))
	}
	c1 := b.Cards[0]
	if c1.ItemID != "I1" || c1.Lane != "Ready" || c1.Issue.Number != 10 || c1.Issue.Repo != "petebeegle-lab/orthanc" {
		t.Errorf("card 1 = %+v", c1)
	}
	if c1.Issue.Author.Login != "petebeegle" || c1.Issue.State != "OPEN" || c1.Issue.Body != "Body I1" {
		t.Errorf("issue 1 = %+v", c1.Issue)
	}
	if c1.Issue.CommentCount != 2 || c1.Issue.LastComment == nil || c1.Issue.LastComment.Author.Login != "stranger" || c1.Issue.LastComment.ID != 77 {
		t.Errorf("last comment = %+v (count %d)", c1.Issue.LastComment, c1.Issue.CommentCount)
	}
	if c1.LastMove == nil || c1.LastMove.Actor.Login != "petebeegle" || c1.LastMove.From != "Backlog" || c1.LastMove.To != "Ready" {
		t.Fatalf("last move = %+v, want petebeegle's move on this board", c1.LastMove)
	}
	if want := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC); !c1.LastMove.At.Equal(want) {
		t.Errorf("move at = %v, want %v", c1.LastMove.At, want)
	}
	c2 := b.Cards[1]
	if c2.Lane != "" || c2.LastMove != nil {
		t.Errorf("card 2 lane = %q move = %+v, want no lane and no move", c2.Lane, c2.LastMove)
	}
}

func TestReadBoardSaysWhichAccountsAreBots(t *testing.T) {
	item := func(id, typename string) obj {
		by := obj{"__typename": typename, "login": "orthanc"}
		it := issueItem(id, "Ready", 10, arr{
			obj{"actor": by, "createdAt": "2026-12-19T09:00:00Z", "previousStatus": "Backlog", "status": "Ready", "project": obj{"id": "PVT_1"}},
		})
		content := it["content"].(obj)
		content["author"] = by
		content["comments"] = obj{"totalCount": 1, "nodes": arr{obj{"databaseId": 77, "createdAt": "2026-12-19T10:00:00Z", "author": by}}}
		return it
	}
	f := newFake(t)
	f.op("ReadBoard", func(map[string]any) any {
		return boardPage(arr{item("I1", "Bot"), item("I2", "User")}, false, "")
	})

	b, err := gh.NewClient(f.srv.Client(), f.srv.URL).ReadBoard(context.Background(), "o", 1)
	if err != nil {
		t.Fatal(err)
	}
	for i, bot := range []bool{true, false} {
		want := gh.Account{Login: "orthanc", Bot: bot}
		c := b.Cards[i]
		if c.Issue.Author != want || c.Issue.LastComment.Author != want || c.LastMove.Actor != want {
			t.Errorf("%s: author %+v, last comment's %+v, mover %+v; want %+v", c.ItemID, c.Issue.Author, c.Issue.LastComment.Author, c.LastMove.Actor, want)
		}
	}

	// The fake answers with fields nobody asked for, and GitHub doesn't.
	query := f.callsTo("ReadBoard")[0].Query
	accounts := regexp.MustCompile(`\b(?:author|actor)\s*\{[^}]*\}`).FindAllString(query, -1)
	if len(accounts) != 3 {
		t.Fatalf("the query selects %q, want the issue's author, the comment's and the move's actor", accounts)
	}
	for _, a := range accounts {
		if !strings.Contains(a, "__typename") {
			t.Errorf("the query doesn't ask for the account's type in %q", a)
		}
	}
}

func TestReadBoardReportsGraphQLErrors(t *testing.T) {
	f := newFake(t)
	f.op("ReadBoard", func(map[string]any) any {
		return obj{"data": nil, "errors": arr{obj{"message": "Could not resolve to a ProjectV2 with the number 9."}}}
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)

	_, err := c.ReadBoard(context.Background(), "petebeegle-lab", 9)
	if err == nil || !strings.Contains(err.Error(), "Could not resolve to a ProjectV2") {
		t.Errorf("err = %v, want the GraphQL message", err)
	}
}

func TestMoveCardSetsStatusOption(t *testing.T) {
	f := newFake(t)
	f.op("MoveCard", func(map[string]any) any {
		return obj{"data": obj{"updateProjectV2ItemFieldValue": obj{"projectV2Item": obj{"id": "I1"}}}}
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)

	if err := c.MoveCard(context.Background(), "PVT_1", "I1", "FIELD_STATUS", "o2"); err != nil {
		t.Fatalf("MoveCard: %v", err)
	}
	calls := f.callsTo("MoveCard")
	if len(calls) != 1 {
		t.Fatalf("MoveCard calls = %d", len(calls))
	}
	v := calls[0].Vars
	if v["project"] != "PVT_1" || v["item"] != "I1" || v["field"] != "FIELD_STATUS" || v["option"] != "o2" {
		t.Errorf("vars = %v", v)
	}
}

func TestReadBoardCountsItemsItCannotSee(t *testing.T) {
	f := newFake(t)
	f.op("ReadBoard", func(vars map[string]any) any {
		hidden := obj{"id": "HIDDEN", "fieldValueByName": nil, "content": nil}
		if vars["after"] == nil {
			return boardPage(arr{hidden, obj{"id": "DRAFT", "fieldValueByName": nil, "content": obj{"__typename": "DraftIssue"}}}, true, "C1")
		}
		return boardPage(arr{hidden, issueItem("I1", "Ready", 10, arr{})}, false, "")
	})
	b, err := gh.NewClient(f.srv.Client(), f.srv.URL).ReadBoard(context.Background(), "petebeegle-lab", 1)
	if err != nil {
		t.Fatal(err)
	}
	if b.Unreadable != 2 || len(b.Cards) != 1 {
		t.Errorf("unreadable = %d, cards = %d; want 2 (a draft is readable) and 1", b.Unreadable, len(b.Cards))
	}
}

// GitHub pages through the items in board order, so a card dragged to an
// earlier page between two requests is on neither.
func TestReadBoardNoticesItemsItMissed(t *testing.T) {
	card := func(id string, n int) obj { return issueItem(id, "Ready", n, arr{}) }
	for name, tc := range map[string]struct {
		first, second obj
		want          bool
	}{
		"every item": {boardPageOf(2, arr{card("I1", 1)}, true, "C1"), boardPageOf(2, arr{card("I2", 2)}, false, ""), false},
		"one dragged past the cursor": {
			boardPageOf(3, arr{card("I1", 1)}, true, "C1"), boardPageOf(3, arr{card("I2", 2)}, false, ""), true},
		"one missed and one read twice": {
			boardPageOf(3, arr{card("I1", 1), card("I2", 2)}, true, "C1"), boardPageOf(3, arr{card("I2", 2)}, false, ""), true},
		"one missed as another was removed": {
			boardPageOf(3, arr{card("I1", 1), card("I2", 2)}, true, "C1"), boardPageOf(2, arr{}, false, ""), true},
		"one missed as another was added": {
			boardPageOf(2, arr{card("I1", 1)}, true, "C1"), boardPageOf(3, arr{card("I3", 3)}, false, ""), true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.op("ReadBoard", func(vars map[string]any) any {
				if vars["after"] == nil {
					return tc.first
				}
				return tc.second
			})
			b, err := gh.NewClient(f.srv.Client(), f.srv.URL).ReadBoard(context.Background(), "petebeegle-lab", 1)
			if err != nil {
				t.Fatal(err)
			}
			if b.Incomplete != tc.want {
				t.Errorf("incomplete = %v, want %v", b.Incomplete, tc.want)
			}
		})
	}
}
