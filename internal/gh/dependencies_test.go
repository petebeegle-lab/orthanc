package gh_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

const blockedByPath = "/repos/o/r/issues/12/dependencies/blocked_by"

func TestBlockedByFollowsPagesAndIgnoresOtherRepositories(t *testing.T) {
	f := newFake(t)
	f.route("GET "+blockedByPath, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" {
			writeJSON(w, arr{obj{"id": 9003, "number": 3, "repository_url": "https://api.github.com/repos/O/R"}})
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?per_page=100&page=2>; rel="next"`, f.srv.URL, blockedByPath))
		writeJSON(w, arr{
			obj{"id": 9001, "number": 1, "repository_url": "https://api.github.com/repos/o/r"},
			obj{"id": 9002, "number": 2, "repository_url": "https://api.github.com/repos/o/other"},
		})
	})
	got, err := gh.NewClient(f.srv.Client(), f.srv.URL).BlockedBy(context.Background(), "o/r", 12)
	if err != nil || !slices.Equal(got, []int{1, 3}) {
		t.Errorf("BlockedBy = %v, %v, want 1 and 3", got, err)
	}
}

func TestAddBlockedBySendsTheBlockersDatabaseID(t *testing.T) {
	f := newFake(t)
	f.route("GET /repos/o/r/issues/3", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, obj{"id": 5_000_000_003, "node_id": "I_3", "number": 3})
	})
	var sent map[string]int64
	f.route("POST "+blockedByPath, func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, obj{"number": 12})
	})
	if err := gh.NewClient(f.srv.Client(), f.srv.URL).AddBlockedBy(context.Background(), "o/r", 12, 3); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent["issue_id"] != 5_000_000_003 {
		t.Errorf("sent %v, want the blocker's ID", sent)
	}
}

func TestARateLimitIsNotARefusal(t *testing.T) {
	for name, tc := range map[string]struct {
		status  int
		header  string // set to value
		value   string
		message string
		detail  string // in the answer's list of errors
		refused bool
	}{
		"no permission":        {403, "X-RateLimit-Remaining", "4000", "Resource not accessible by integration", "", true},
		"not found":            {404, "", "", "Not Found", "", true},
		"deleted":              {410, "", "", "This issue was deleted", "", true},
		"unprocessable":        {422, "", "", "Validation Failed", "", true},
		"no requests left":     {403, "X-RateLimit-Remaining", "0", "Forbidden", "", false},
		"told to wait":         {403, "Retry-After", "60", "Forbidden", "", false},
		"secondary, by name":   {403, "", "", "You have exceeded a secondary rate limit.", "", false},
		"too many requests":    {429, "", "", "Too Many Requests", "", false},
		"GitHub is having one": {500, "", "", "Server Error", "", false},
		"too many new issues":  {422, "", "", "was submitted too quickly", "", false},
		"the same, as detail":  {422, "", "", "Validation Failed", "was submitted too quickly", false},
		"another detail":       {422, "", "", "Validation Failed", "body is too long", true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.route("GET "+blockedByPath, func(w http.ResponseWriter, _ *http.Request) {
				if tc.header != "" {
					w.Header().Set(tc.header, tc.value)
				}
				w.WriteHeader(tc.status)
				writeJSON(w, obj{"message": tc.message, "errors": arr{obj{"resource": "Issue", "code": "custom", "message": tc.detail}}})
			})
			_, err := gh.NewClient(f.srv.Client(), f.srv.URL).BlockedBy(context.Background(), "o/r", 12)
			if err == nil || gh.IsRefused(err) != tc.refused {
				t.Errorf("err = %v, IsRefused = %v, want %v", err, gh.IsRefused(err), tc.refused)
			}
		})
	}
	if gh.IsRefused(errors.New("connection reset")) {
		t.Error("a network error counts as a refusal")
	}
}
