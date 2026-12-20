package gh

import (
	"context"
	"strconv"
)

const repoIDsQuery = `query RepoIDs($owner: String!, $name: String!) {
  repository(owner: $owner, name: $name) { id owner { id } }
}`

// RepoIDs returns the GraphQL node IDs of a repository and its owner.
func (c *Client) RepoIDs(ctx context.Context, owner, name string) (repoID, ownerID string, err error) {
	var d struct {
		Repository *struct {
			ID    string `json:"id"`
			Owner struct {
				ID string `json:"id"`
			} `json:"owner"`
		} `json:"repository"`
	}
	if err := c.graphql(ctx, "RepoIDs", repoIDsQuery, map[string]any{"owner": owner, "name": name}, &d); err != nil {
		return "", "", err
	}
	if d.Repository == nil {
		return "", "", &HTTPError{Method: "GraphQL", URL: owner + "/" + name, Status: 404, Message: "repository not found"}
	}
	return d.Repository.ID, d.Repository.Owner.ID, nil
}

const createProjectMutation = `mutation CreateProject($owner: ID!, $repo: ID!, $title: String!) {
  createProjectV2(input: {ownerId: $owner, repositoryId: $repo, title: $title}) {
    projectV2 { number }
  }
}`

// CreateProject creates a board owned by ownerID, linked to repoID, and
// returns its number.
func (c *Client) CreateProject(ctx context.Context, ownerID, repoID, title string) (int, error) {
	var d struct {
		CreateProjectV2 struct {
			ProjectV2 struct {
				Number int `json:"number"`
			} `json:"projectV2"`
		} `json:"createProjectV2"`
	}
	vars := map[string]any{"owner": ownerID, "repo": repoID, "title": title}
	if err := c.graphql(ctx, "CreateProject", createProjectMutation, vars, &d); err != nil {
		return 0, err
	}
	return d.CreateProjectV2.ProjectV2.Number, nil
}

const setStatusOptionsMutation = `mutation SetStatusOptions($field: ID!, $options: [ProjectV2SingleSelectFieldOptionInput!]) {
  updateProjectV2Field(input: {fieldId: $field, singleSelectOptions: $options}) {
    projectV2Field { ... on ProjectV2SingleSelectField { id } }
  }
}`

// SetStatusOptions replaces the Status field's options with opts. Options
// that carry an ID keep it, so cards already in that lane stay there.
func (c *Client) SetStatusOptions(ctx context.Context, fieldID string, opts []Option) error {
	return c.graphql(ctx, "SetStatusOptions", setStatusOptionsMutation, map[string]any{"field": fieldID, "options": opts}, nil)
}

func itoa(n int) string { return strconv.Itoa(n) }
