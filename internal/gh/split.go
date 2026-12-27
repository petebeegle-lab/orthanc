package gh

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Parent is what a sub-issue needs to know of the issue it goes under.
type Parent struct {
	ID          string // GraphQL node ID, as are the other IDs here
	RepoID      string
	MilestoneID string // "" when the issue has no milestone
	SubIssues   []SubIssue
}

// SubIssue is one issue under a parent, open or closed.
type SubIssue struct {
	ID        string
	Number    int
	Author    string
	ByBot     bool // GitHub says the author is a bot
	CreatedAt time.Time
}

const parentIssueQuery = `query ParentIssue($owner: String!, $name: String!, $number: Int!, $after: String) {
  repository(owner: $owner, name: $name) {
    id
    issue(number: $number) {
      id
      milestone { id }
      subIssues(first: 100, after: $after) {
        pageInfo { hasNextPage endCursor }
        nodes { id number createdAt author { __typename login } }
      }
    }
  }
}`

// ParentIssue reads issue number in repo (owner/name) and all its sub-issues.
func (c *Client) ParentIssue(ctx context.Context, repo string, number int) (Parent, error) {
	owner, name, _ := strings.Cut(repo, "/")
	var p Parent
	var after any
	for {
		var d struct {
			Repository *struct {
				ID    string `json:"id"`
				Issue *struct {
					ID        string `json:"id"`
					Milestone *struct {
						ID string `json:"id"`
					} `json:"milestone"`
					SubIssues struct {
						PageInfo struct {
							HasNextPage bool   `json:"hasNextPage"`
							EndCursor   string `json:"endCursor"`
						} `json:"pageInfo"`
						Nodes []struct {
							ID        string    `json:"id"`
							Number    int       `json:"number"`
							CreatedAt time.Time `json:"createdAt"`
							Author    *login    `json:"author"`
						} `json:"nodes"`
					} `json:"subIssues"`
				} `json:"issue"`
			} `json:"repository"`
		}
		vars := map[string]any{"owner": owner, "name": name, "number": number, "after": after}
		if err := c.graphql(ctx, "ParentIssue", parentIssueQuery, vars, &d); err != nil {
			return Parent{}, err
		}
		if d.Repository == nil || d.Repository.Issue == nil {
			return Parent{}, fmt.Errorf("ParentIssue: no issue %s#%d", repo, number)
		}
		is := d.Repository.Issue
		p.ID, p.RepoID = is.ID, d.Repository.ID
		if is.Milestone != nil {
			p.MilestoneID = is.Milestone.ID
		}
		for _, n := range is.SubIssues.Nodes {
			p.SubIssues = append(p.SubIssues, SubIssue{ID: n.ID, Number: n.Number, Author: loginOf(n.Author), ByBot: n.Author.isBot(), CreatedAt: n.CreatedAt})
		}
		if !is.SubIssues.PageInfo.HasNextPage {
			return p, nil
		}
		after = is.SubIssues.PageInfo.EndCursor
	}
}

const createSubIssueMutation = `mutation CreateSubIssue($repo: ID!, $parent: ID!, $milestone: ID, $title: String!, $body: String!) {
  createIssue(input: {repositoryId: $repo, parentIssueId: $parent, milestoneId: $milestone, title: $title, body: $body}) {
    issue { id number }
  }
}`

// CreateSubIssue opens an issue under p, in p's milestone if it has one. The
// link and the milestone are part of the one call, so no issue is ever left
// without them.
func (c *Client) CreateSubIssue(ctx context.Context, p Parent, title, body string) (id string, number int, err error) {
	var d struct {
		CreateIssue struct {
			Issue struct {
				ID     string `json:"id"`
				Number int    `json:"number"`
			} `json:"issue"`
		} `json:"createIssue"`
	}
	vars := map[string]any{"repo": p.RepoID, "parent": p.ID, "milestone": nil, "title": title, "body": body}
	if p.MilestoneID != "" {
		vars["milestone"] = p.MilestoneID
	}
	if err := c.graphql(ctx, "CreateSubIssue", createSubIssueMutation, vars, &d); err != nil {
		return "", 0, err
	}
	return d.CreateIssue.Issue.ID, d.CreateIssue.Issue.Number, nil
}

const addCardMutation = `mutation AddCard($project: ID!, $issue: ID!) {
  addProjectV2ItemById(input: {projectId: $project, contentId: $issue}) {
    item {
      id
      fieldValueByName(name: "Status") {
        ... on ProjectV2ItemFieldSingleSelectValue { name }
      }
    }
  }
}`

// AddCard puts an issue on a board and returns its card's ID and lane, "" when
// it has none. GitHub returns the card already there if the issue has one.
func (c *Client) AddCard(ctx context.Context, projectID, issueID string) (itemID, lane string, err error) {
	var d struct {
		Add struct {
			Item struct {
				ID     string `json:"id"`
				Status *struct {
					Name string `json:"name"`
				} `json:"fieldValueByName"`
			} `json:"item"`
		} `json:"addProjectV2ItemById"`
	}
	if err := c.graphql(ctx, "AddCard", addCardMutation, map[string]any{"project": projectID, "issue": issueID}, &d); err != nil {
		return "", "", err
	}
	if s := d.Add.Item.Status; s != nil {
		lane = s.Name
	}
	return d.Add.Item.ID, lane, nil
}
