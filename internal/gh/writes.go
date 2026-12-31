package gh

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// CreateComment adds a comment to an issue or pull request and returns its ID.
func (c *Client) CreateComment(ctx context.Context, repo string, number int, body string) (int64, error) {
	var resp struct {
		ID int64 `json:"id"`
	}
	path := "/repos/" + repo + "/issues/" + strconv.Itoa(number) + "/comments"
	if _, err := c.rest(ctx, "POST", path, map[string]string{"body": body}, &resp); err != nil {
		return 0, err
	}
	return resp.ID, nil
}

// UpdateComment replaces a comment's body.
func (c *Client) UpdateComment(ctx context.Context, repo string, id int64, body string) error {
	path := "/repos/" + repo + "/issues/comments/" + strconv.FormatInt(id, 10)
	_, err := c.rest(ctx, "PATCH", path, map[string]string{"body": body}, nil)
	return err
}

// DefaultBranch returns a repository's default branch.
func (c *Client) DefaultBranch(ctx context.Context, repo string) (string, error) {
	var resp struct {
		DefaultBranch string `json:"default_branch"`
	}
	if _, err := c.rest(ctx, "GET", "/repos/"+repo, nil, &resp); err != nil {
		return "", err
	}
	return resp.DefaultBranch, nil
}

// PR is a pull request.
type PR struct {
	Number int
	State  string // open or closed
	Merged bool
	URL    string

	Author    Account
	Body      string // may be empty
	CreatedAt time.Time
	UpdatedAt time.Time

	Head     string // the branch it is from
	HeadRepo string // the repository (owner/name) of that branch, empty if it is gone
	MergedBy string // the login; only ReadPR fills it in
}

type prJSON struct {
	Number   int        `json:"number"`
	State    string     `json:"state"`
	MergedAt *time.Time `json:"merged_at"`
	HTMLURL  string     `json:"html_url"`
	User     *login     `json:"user"`
	Body     string     `json:"body"` // null when empty
	Created  time.Time  `json:"created_at"`
	Updated  time.Time  `json:"updated_at"`
	MergedBy *login     `json:"merged_by"`
	Head     struct {
		Ref  string `json:"ref"`
		Repo *struct {
			FullName string `json:"full_name"`
		} `json:"repo"` // null when a fork was deleted
	} `json:"head"`
}

func (p prJSON) pr() PR {
	pr := PR{Number: p.Number, State: p.State, Merged: p.MergedAt != nil, URL: p.HTMLURL,
		Author: accountOf(p.User), Body: p.Body, CreatedAt: p.Created, UpdatedAt: p.Updated,
		Head: p.Head.Ref, MergedBy: accountOf(p.MergedBy).Login}
	if p.Head.Repo != nil {
		pr.HeadRepo = p.Head.Repo.FullName
	}
	return pr
}

// FindPR returns the newest pull request from branch head in repo (its own
// owner), open or closed, or nil when there is none.
func (c *Client) FindPR(ctx context.Context, repo, head string) (*PR, error) {
	var resp []prJSON
	if _, err := c.rest(ctx, "GET", pullsFrom(repo, head, 10), nil, &resp); err != nil {
		return nil, err
	}
	if len(resp) == 0 {
		return nil, nil
	}
	pr := resp[0].pr()
	return &pr, nil
}

// FindPRs lists every pull request from branch head in repo (its own owner),
// open or closed, newest first.
func (c *Client) FindPRs(ctx context.Context, repo, head string) ([]PR, error) {
	var all []PR
	url := pullsFrom(repo, head, 100)
	for url != "" {
		var page []prJSON
		h, err := c.rest(ctx, "GET", url, nil, &page)
		if err != nil {
			return nil, err
		}
		for _, p := range page {
			all = append(all, p.pr())
		}
		url = nextLink(h)
	}
	return all, nil
}

// pullsFrom is the path that lists the pull requests from branch head, open or
// closed. GitHub's default order is newest first.
func pullsFrom(repo, head string, perPage int) string {
	owner, _, _ := strings.Cut(repo, "/")
	q := url.Values{"head": {owner + ":" + head}, "state": {"all"}, "per_page": {strconv.Itoa(perPage)}}
	return "/repos/" + repo + "/pulls?" + q.Encode()
}

// NewPR is a pull request to open.
type NewPR struct {
	Title string `json:"title"`
	Head  string `json:"head"`
	Base  string `json:"base"`
	Body  string `json:"body"`
}

// CreatePR opens a pull request.
func (c *Client) CreatePR(ctx context.Context, repo string, p NewPR) (PR, error) {
	var resp prJSON
	if _, err := c.rest(ctx, "POST", "/repos/"+repo+"/pulls", p, &resp); err != nil {
		return PR{}, err
	}
	return resp.pr(), nil
}

// UpdatePR replaces a pull request's description, and nothing else of it.
func (c *Client) UpdatePR(ctx context.Context, repo string, number int, body string) error {
	_, err := c.rest(ctx, "PATCH", "/repos/"+repo+"/pulls/"+strconv.Itoa(number), map[string]string{"body": body}, nil)
	return err
}
