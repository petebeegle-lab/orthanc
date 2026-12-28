package gh

import (
	"context"
	"net/http"
	"strconv"
	"time"
)

// Review is a submitted pull request review.
type Review struct {
	Author      Account
	State       string // APPROVED, CHANGES_REQUESTED, COMMENTED or DISMISSED
	Body        string // may be empty
	SubmittedAt time.Time
}

// ReviewComment is a comment on a line, a range or a whole file of a pull
// request's diff.
type ReviewComment struct {
	ID        int64
	ReplyTo   int64 // the ID of the thread's first comment; zero for that comment
	Author    Account
	Body      string
	CreatedAt time.Time
	Path      string
	// Line is the last line commented on, zero once later commits have made the
	// comment outdated. StartLine is the first, zero for a single line. The
	// Original fields say where the comment was made, at OriginalCommit.
	StartLine, Line                 int
	OriginalStartLine, OriginalLine int
	OriginalCommit                  string
	OldSide                         bool // the lines are of the base version, as on a removed line
	WholeFile                       bool // the comment is on the file, not on a line
}

// Diff is a pull request's diff, as far as it was read.
type Diff struct {
	Text     string
	Cut      bool // the diff is longer than Text
	TooLarge bool // GitHub refused to serve the diff; Text is empty
}

// Reviews lists every review on a pull request, oldest first.
func (c *Client) Reviews(ctx context.Context, repo string, number int) ([]Review, error) {
	var all []Review
	url := pullPath(repo, number) + "/reviews?per_page=100"
	for url != "" {
		var page []struct {
			State       string    `json:"state"`
			Body        string    `json:"body"`
			SubmittedAt time.Time `json:"submitted_at"`
			User        *login    `json:"user"`
		}
		h, err := c.rest(ctx, "GET", url, nil, &page)
		if err != nil {
			return nil, err
		}
		for _, p := range page {
			all = append(all, Review{Author: accountOf(p.User), State: p.State, Body: p.Body, SubmittedAt: p.SubmittedAt})
		}
		url = nextLink(h)
	}
	return all, nil
}

// ReviewComments lists every inline comment on a pull request, oldest first.
func (c *Client) ReviewComments(ctx context.Context, repo string, number int) ([]ReviewComment, error) {
	var all []ReviewComment
	url := pullPath(repo, number) + "/comments?sort=created&direction=asc&per_page=100"
	for url != "" {
		// A null line number decodes as zero.
		var page []struct {
			ID                int64     `json:"id"`
			ReplyTo           int64     `json:"in_reply_to_id"`
			Body              string    `json:"body"`
			CreatedAt         time.Time `json:"created_at"`
			User              *login    `json:"user"`
			Path              string    `json:"path"`
			StartLine         int       `json:"start_line"`
			Line              int       `json:"line"`
			OriginalStartLine int       `json:"original_start_line"`
			OriginalLine      int       `json:"original_line"`
			OriginalCommit    string    `json:"original_commit_id"`
			Side              string    `json:"side"`
			SubjectType       string    `json:"subject_type"`
		}
		h, err := c.rest(ctx, "GET", url, nil, &page)
		if err != nil {
			return nil, err
		}
		for _, p := range page {
			all = append(all, ReviewComment{
				ID: p.ID, ReplyTo: p.ReplyTo, Author: accountOf(p.User), Body: p.Body, CreatedAt: p.CreatedAt,
				Path: p.Path, StartLine: p.StartLine, Line: p.Line,
				OriginalStartLine: p.OriginalStartLine, OriginalLine: p.OriginalLine, OriginalCommit: p.OriginalCommit,
				OldSide: p.Side == "LEFT", WholeFile: p.SubjectType == "file",
			})
		}
		url = nextLink(h)
	}
	return all, nil
}

// PRDiff returns at most limit bytes of a pull request's diff. The cut can
// fall anywhere, even inside a character.
func (c *Client) PRDiff(ctx context.Context, repo string, number, limit int) (Diff, error) {
	u := c.baseURL + pullPath(repo, number)
	status, _, body, cut, err := c.getUpTo(ctx, u, http.Header{"Accept": {"application/vnd.github.diff"}}, int64(limit))
	switch {
	case err != nil:
		return Diff{}, err
	case status == http.StatusNotAcceptable:
		return Diff{TooLarge: true}, nil
	case status < 200 || status > 299:
		return Diff{}, &HTTPError{Method: "GET", URL: u, Status: status, Message: snippet(body)}
	}
	return Diff{Text: string(body), Cut: cut}, nil
}

func pullPath(repo string, number int) string {
	return "/repos/" + repo + "/pulls/" + strconv.Itoa(number)
}
