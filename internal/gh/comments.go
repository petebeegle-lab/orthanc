package gh

import (
	"context"
	"strconv"
	"time"
)

// Comment is an issue comment.
type Comment struct {
	ID        int64
	Author    Account
	Body      string
	CreatedAt time.Time
}

// Comments lists every comment on an issue, oldest first (repo is owner/name).
func (c *Client) Comments(ctx context.Context, repo string, number int) ([]Comment, error) {
	var all []Comment
	url := "/repos/" + repo + "/issues/" + strconv.Itoa(number) + "/comments?per_page=100"
	for url != "" {
		var page []struct {
			ID        int64     `json:"id"`
			Body      string    `json:"body"`
			CreatedAt time.Time `json:"created_at"`
			User      *login    `json:"user"`
		}
		h, err := c.rest(ctx, "GET", url, nil, &page)
		if err != nil {
			return nil, err
		}
		for _, p := range page {
			all = append(all, Comment{ID: p.ID, Author: accountOf(p.User), Body: p.Body, CreatedAt: p.CreatedAt})
		}
		url = nextLink(h)
	}
	return all, nil
}
