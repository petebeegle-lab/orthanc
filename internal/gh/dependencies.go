package gh

import (
	"context"
	"strconv"
	"strings"
)

// BlockedBy lists the issues in repo (owner/name) that block issue number there,
// open or closed. Blockers in other repositories are left out.
func (c *Client) BlockedBy(ctx context.Context, repo string, number int) ([]int, error) {
	var all []int
	url := blockedBy(repo, number) + "?per_page=100"
	for url != "" {
		var page []struct {
			Number int    `json:"number"`
			Repo   string `json:"repository_url"`
		}
		h, err := c.rest(ctx, "GET", url, nil, &page)
		if err != nil {
			return nil, err
		}
		for _, p := range page {
			if strings.HasSuffix(strings.ToLower(p.Repo), "/repos/"+strings.ToLower(repo)) {
				all = append(all, p.Number)
			}
		}
		url = nextLink(h)
	}
	return all, nil
}

// AddBlockedBy records on GitHub that issue number is blocked by issue blocker,
// both in repo.
func (c *Client) AddBlockedBy(ctx context.Context, repo string, number, blocker int) error {
	// GitHub takes the blocker's database ID, not its number.
	var is struct {
		ID int64 `json:"id"`
	}
	if _, err := c.rest(ctx, "GET", "/repos/"+repo+"/issues/"+strconv.Itoa(blocker), nil, &is); err != nil {
		return err
	}
	_, err := c.rest(ctx, "POST", blockedBy(repo, number), map[string]int64{"issue_id": is.ID}, nil)
	return err
}

func blockedBy(repo string, number int) string {
	return "/repos/" + repo + "/issues/" + strconv.Itoa(number) + "/dependencies/blocked_by"
}
