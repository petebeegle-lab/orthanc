package gh_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

func contains(s, sub string) bool { return strings.Contains(s, sub) }

func TestCommentsFollowsPagination(t *testing.T) {
	f := newFake(t)
	f.route("GET /repos/petebeegle-lab/orthanc/issues/10/comments", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" {
			writeJSON(w, arr{obj{"id": 2, "body": "second", "created_at": "2026-12-19T11:00:00Z", "user": obj{"login": "stranger"}}})
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%s/repos/petebeegle-lab/orthanc/issues/10/comments?per_page=100&page=2>; rel="next"`, f.srv.URL))
		writeJSON(w, arr{obj{"id": 1, "body": "first", "created_at": "2026-12-19T10:00:00Z", "user": obj{"login": "petebeegle"}}})
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)

	cs, err := c.Comments(context.Background(), "petebeegle-lab/orthanc", 10)
	if err != nil {
		t.Fatalf("Comments: %v", err)
	}
	if len(cs) != 2 || cs[0].ID != 1 || cs[0].Author.Login != "petebeegle" || cs[0].Body != "first" || cs[1].ID != 2 || cs[1].Author.Login != "stranger" {
		t.Errorf("comments = %+v", cs)
	}
	if cs[0].CreatedAt.IsZero() {
		t.Error("CreatedAt not parsed")
	}
}
