package gh_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

// paged serves first, then second on page 2, linked as GitHub links pages.
func (f *fakeGitHub) paged(path string, first, second any) {
	f.route("GET "+path, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" {
			writeJSON(w, second)
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?per_page=100&page=2>; rel="next"`, f.srv.URL, path))
		writeJSON(w, first)
	})
}

func TestReviewsFollowsPagination(t *testing.T) {
	f := newFake(t)
	f.paged("/repos/o/r/pulls/41/reviews",
		arr{obj{"id": 1, "state": "CHANGES_REQUESTED", "body": "Fix it.", "submitted_at": "2026-12-19T10:00:00Z", "user": obj{"login": "petebeegle"}}},
		arr{obj{"id": 2, "state": "COMMENTED", "body": "", "submitted_at": "2026-12-19T11:00:00Z", "user": nil}})

	got, err := gh.NewClient(f.srv.Client(), f.srv.URL).Reviews(context.Background(), "o/r", 41)
	if err != nil {
		t.Fatalf("Reviews: %v", err)
	}
	at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	if len(got) != 2 || got[0] != (gh.Review{Author: gh.Account{Login: "petebeegle"}, State: "CHANGES_REQUESTED", Body: "Fix it.", SubmittedAt: at}) {
		t.Fatalf("reviews = %+v", got)
	}
	if got[1].Author != (gh.Account{}) || got[1].State != "COMMENTED" {
		t.Errorf("a deleted author's review = %+v", got[1])
	}
}

func TestReviewCommentsFollowsPagination(t *testing.T) {
	f := newFake(t)
	f.paged("/repos/o/r/pulls/41/comments",
		arr{obj{
			"id": 1, "path": "a.go", "body": "Wrong.", "created_at": "2026-12-19T10:00:00Z", "user": obj{"login": "petebeegle"},
			"start_line": 3, "line": 5, "original_start_line": 2, "original_line": 4, "original_commit_id": "abc", "side": "RIGHT", "subject_type": "line",
		}},
		arr{obj{
			"id": 2, "in_reply_to_id": 1, "path": "a.go", "body": "Agreed.", "created_at": "2026-12-19T11:00:00Z", "user": nil,
			"start_line": nil, "line": nil, "original_start_line": nil, "original_line": 4, "original_commit_id": "abc", "side": "LEFT", "subject_type": "file",
		}})

	got, err := gh.NewClient(f.srv.Client(), f.srv.URL).ReviewComments(context.Background(), "o/r", 41)
	if err != nil {
		t.Fatalf("ReviewComments: %v", err)
	}
	at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	want := []gh.ReviewComment{
		{ID: 1, Author: gh.Account{Login: "petebeegle"}, Body: "Wrong.", CreatedAt: at, Path: "a.go", StartLine: 3, Line: 5, OriginalStartLine: 2, OriginalLine: 4, OriginalCommit: "abc"},
		{ID: 2, ReplyTo: 1, Body: "Agreed.", CreatedAt: at.Add(time.Hour), Path: "a.go", OriginalLine: 4, OriginalCommit: "abc", OldSide: true, WholeFile: true},
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("review comments = %+v\nwant %+v", got, want)
	}
}

func TestPRDiff(t *testing.T) {
	const limit = 100
	exact := strings.Repeat("x", limit)
	for name, tc := range map[string]struct {
		status int
		body   string
		want   gh.Diff
	}{
		"small":         {200, "diff --git a b\n", gh.Diff{Text: "diff --git a b\n"}},
		"at the limit":  {200, exact, gh.Diff{Text: exact}},
		"over":          {200, exact + "y", gh.Diff{Text: exact, Cut: true}},
		"refused (406)": {406, `{"message":"Sorry, the diff exceeded the maximum number of lines (20000)"}`, gh.Diff{TooLarge: true}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.route("GET /repos/o/r/pulls/41", func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Accept"); got != "application/vnd.github.diff" {
					t.Errorf("Accept = %q", got)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			got, err := gh.NewClient(f.srv.Client(), f.srv.URL).PRDiff(context.Background(), "o/r", 41, limit)
			if err != nil || got != tc.want {
				t.Errorf("PRDiff = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestPRDiffReturnsOtherErrors(t *testing.T) {
	f := newFake(t)
	f.route("GET /repos/o/r/pulls/41", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(strings.Repeat("x", 500)))
	})
	_, err := gh.NewClient(f.srv.Client(), f.srv.URL).PRDiff(context.Background(), "o/r", 41, 100)
	var he *gh.HTTPError
	if !errors.As(err, &he) || he.Status != http.StatusBadGateway {
		t.Errorf("err = %v, want the 502", err)
	}
}
