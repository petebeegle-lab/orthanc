package gh

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// ErrGone means an issue is no longer in its repository: it was deleted, or
// transferred to another one.
var ErrGone = errors.New("the issue was deleted or transferred")

// Issue reads issue number in repo (owner/name), open or closed. The comment
// fields are left empty. The error is ErrGone if the issue isn't there any more.
func (c *Client) Issue(ctx context.Context, repo string, number int) (Issue, error) {
	var is struct {
		Title  string `json:"title"`
		Body   string `json:"body"` // null when empty
		State  string `json:"state"`
		Reason string `json:"state_reason"` // null when GitHub has none
		User   *login `json:"user"`
		Repo   string `json:"repository_url"`
	}
	_, err := c.rest(ctx, "GET", "/repos/"+repo+"/issues/"+strconv.Itoa(number), nil, &is)
	var he *HTTPError
	if errors.As(err, &he) && (he.Status == http.StatusNotFound || he.Status == http.StatusGone) {
		return Issue{}, fmt.Errorf("%w: %w", ErrGone, err)
	}
	if err != nil {
		return Issue{}, err
	}
	if !inRepo(is.Repo, repo) { // GitHub redirected to where it is now
		return Issue{}, fmt.Errorf("%w: %s#%d", ErrGone, repo, number)
	}
	out := Issue{Repo: repo, Number: number, Title: is.Title, Body: is.Body, Author: loginOf(is.User), ByBot: is.User.isBot(), State: strings.ToUpper(is.State)}
	if out.State == "CLOSED" {
		out.CloseReason = strings.ToUpper(is.Reason)
	}
	return out, nil
}

// inRepo reports whether an API URL is that of repo (owner/name).
func inRepo(url, repo string) bool {
	return strings.HasSuffix(strings.ToLower(url), "/repos/"+strings.ToLower(repo))
}

// Milestone is an open milestone.
type Milestone struct {
	Title       string
	Description string // may be empty
	Author      string
}

// OpenIssues lists every open issue in repo (owner/name), oldest first. An issue
// needs no card to be listed. The comment fields are left empty.
func (c *Client) OpenIssues(ctx context.Context, repo string) ([]Issue, error) {
	var all []Issue
	// Oldest first, so an issue opened between two pages can't shift the rest.
	url := "/repos/" + repo + "/issues?state=open&sort=created&direction=asc&per_page=100"
	for url != "" {
		var page []struct {
			Number int       `json:"number"`
			Title  string    `json:"title"`
			Body   string    `json:"body"` // null when empty
			State  string    `json:"state"`
			User   *login    `json:"user"`
			PR     *struct{} `json:"pull_request"` // GitHub lists pull requests as issues
		}
		h, err := c.rest(ctx, "GET", url, nil, &page)
		if err != nil {
			return nil, err
		}
		for _, p := range page {
			if p.PR == nil {
				all = append(all, Issue{Repo: repo, Number: p.Number, Title: p.Title, Body: p.Body, Author: loginOf(p.User), ByBot: p.User.isBot(), State: strings.ToUpper(p.State)})
			}
		}
		url = nextLink(h)
	}
	return all, nil
}

// OpenMilestones lists every open milestone in repo (owner/name).
func (c *Client) OpenMilestones(ctx context.Context, repo string) ([]Milestone, error) {
	var all []Milestone
	url := "/repos/" + repo + "/milestones?state=open&per_page=100"
	for url != "" {
		var page []struct {
			Title       string `json:"title"`
			Description string `json:"description"` // null when empty
			Creator     *login `json:"creator"`
		}
		h, err := c.rest(ctx, "GET", url, nil, &page)
		if err != nil {
			return nil, err
		}
		for _, p := range page {
			all = append(all, Milestone{Title: p.Title, Description: p.Description, Author: loginOf(p.Creator)})
		}
		url = nextLink(h)
	}
	return all, nil
}
