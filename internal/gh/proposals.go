package gh

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ClosedPRs lists the closed pull requests in repo (owner/name) that were updated
// at since or later, latest update first. A zero since lists them all.
func (c *Client) ClosedPRs(ctx context.Context, repo string, since time.Time) ([]PR, error) {
	var all []PR
	url := "/repos/" + repo + "/pulls?state=closed&sort=updated&direction=desc&per_page=100"
	for url != "" {
		var page []prJSON
		h, err := c.rest(ctx, "GET", url, nil, &page)
		if err != nil {
			return nil, err
		}
		for _, p := range page {
			if p.Updated.Before(since) {
				return all, nil
			}
			all = append(all, p.pr())
		}
		url = nextLink(h)
	}
	return all, nil
}

// ReadPR reads one pull request. Only this call says who merged it: GitHub's lists
// leave that out.
func (c *Client) ReadPR(ctx context.Context, repo string, number int) (PR, error) {
	var p prJSON
	if _, err := c.rest(ctx, "GET", pullPath(repo, number), nil, &p); err != nil {
		return PR{}, err
	}
	return p.pr(), nil
}

// CreateIssue opens an issue in repo with no parent, milestone or labels. It
// returns the issue's GraphQL node ID and its number.
func (c *Client) CreateIssue(ctx context.Context, repo, title, body string) (id string, number int, err error) {
	var is struct {
		ID     string `json:"node_id"`
		Number int    `json:"number"`
	}
	if _, err := c.rest(ctx, "POST", "/repos/"+repo+"/issues", map[string]string{"title": title, "body": body}, &is); err != nil {
		return "", 0, err
	}
	return is.ID, is.Number, nil
}

// NewestIssue returns the highest number in use in repo, 0 if there is none. Pull
// requests count: they share the numbers.
func (c *Client) NewestIssue(ctx context.Context, repo string) (int, error) {
	var page []struct {
		Number int `json:"number"`
	}
	if _, err := c.rest(ctx, "GET", "/repos/"+repo+"/issues?state=all&sort=created&direction=desc&per_page=1", nil, &page); err != nil {
		return 0, err
	}
	if len(page) == 0 {
		return 0, nil
	}
	return page[0].Number, nil
}

// NewIssue is an issue as IssuesAfter lists it.
type NewIssue struct {
	ID        string // GraphQL node ID
	Number    int
	Author    string
	ByBot     bool // GitHub says the author is a bot
	HasParent bool // it is a sub-issue, of an issue in any repository
}

const issuesAfterQuery = `query IssuesAfter($owner: String!, $name: String!, $after: String) {
  repository(owner: $owner, name: $name) {
    issues(first: 100, after: $after, orderBy: {field: CREATED_AT, direction: DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes { id number author { __typename login } parent { number } }
    }
  }
}`

// IssuesAfter lists the issues in repo with a number above number, open or closed,
// oldest first. Pull requests aren't in it.
func (c *Client) IssuesAfter(ctx context.Context, repo string, number int) ([]NewIssue, error) {
	owner, name, _ := strings.Cut(repo, "/")
	var all []NewIssue
	var after any
	for {
		var d struct {
			Repository *struct {
				Issues struct {
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
					Nodes []struct {
						ID     string    `json:"id"`
						Number int       `json:"number"`
						Author *login    `json:"author"`
						Parent *struct{} `json:"parent"`
					} `json:"nodes"`
				} `json:"issues"`
			} `json:"repository"`
		}
		if err := c.graphql(ctx, "IssuesAfter", issuesAfterQuery, map[string]any{"owner": owner, "name": name, "after": after}, &d); err != nil {
			return nil, err
		}
		if d.Repository == nil {
			return nil, fmt.Errorf("IssuesAfter: no repository %s", repo)
		}
		is := d.Repository.Issues
		more := is.PageInfo.HasNextPage
		for _, n := range is.Nodes {
			if n.Number <= number {
				more = false
				break
			}
			all = append(all, NewIssue{ID: n.ID, Number: n.Number, Author: loginOf(n.Author), ByBot: n.Author.isBot(), HasParent: n.Parent != nil})
		}
		if !more {
			slices.SortFunc(all, func(a, b NewIssue) int { return a.Number - b.Number })
			return all, nil
		}
		after = is.PageInfo.EndCursor
	}
}

const parentOfQuery = `query ParentOf($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    issue(number: $number) { parent { number repository { nameWithOwner } } }
  }
}`

// ParentOf returns the number of the issue that issue number is a sub-issue of, 0
// if it has none in the same repository.
func (c *Client) ParentOf(ctx context.Context, repo string, number int) (int, error) {
	owner, name, _ := strings.Cut(repo, "/")
	var d struct {
		Repository *struct {
			Issue *struct {
				Parent *struct {
					Number     int `json:"number"`
					Repository struct {
						NameWithOwner string `json:"nameWithOwner"`
					} `json:"repository"`
				} `json:"parent"`
			} `json:"issue"`
		} `json:"repository"`
	}
	if err := c.graphql(ctx, "ParentOf", parentOfQuery, map[string]any{"owner": owner, "name": name, "number": number}, &d); err != nil {
		return 0, err
	}
	if d.Repository == nil || d.Repository.Issue == nil {
		return 0, fmt.Errorf("ParentOf: no issue %s#%d", repo, number)
	}
	p := d.Repository.Issue.Parent
	if p == nil || !strings.EqualFold(p.Repository.NameWithOwner, repo) {
		return 0, nil
	}
	return p.Number, nil
}
