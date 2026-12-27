package gh

import (
	"context"
	"strings"
)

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
