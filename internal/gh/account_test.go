package gh_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

// Whatever names an account over REST says whether GitHub calls it a bot.
func TestRESTAccountsSayWhetherTheyAreBots(t *testing.T) {
	users := arr{obj{"login": "orthanc[bot]", "type": "Bot"}, obj{"login": "orthanc", "type": "User"}, nil}
	want := []gh.Account{{Login: "orthanc[bot]", Bot: true}, {Login: "orthanc"}, {}}

	ctx := context.Background()
	for name, tc := range map[string]struct {
		path, field string
		read        func(*gh.Client) ([]gh.Account, error)
	}{
		"comments": {"/repos/o/r/issues/7/comments", "user", func(c *gh.Client) ([]gh.Account, error) {
			got, err := c.Comments(ctx, "o/r", 7)
			return accounts(got, func(x gh.Comment) gh.Account { return x.Author }), err
		}},
		"issues": {"/repos/o/r/issues", "user", func(c *gh.Client) ([]gh.Account, error) {
			got, err := c.OpenIssues(ctx, "o/r")
			return accounts(got, func(x gh.Issue) gh.Account { return x.Author }), err
		}},
		"milestones": {"/repos/o/r/milestones", "creator", func(c *gh.Client) ([]gh.Account, error) {
			got, err := c.OpenMilestones(ctx, "o/r")
			return accounts(got, func(x gh.Milestone) gh.Account { return x.Author }), err
		}},
		"pull requests": {"/repos/o/r/pulls", "user", func(c *gh.Client) ([]gh.Account, error) {
			got, err := c.FindPRs(ctx, "o/r", "b")
			return accounts(got, func(x gh.PR) gh.Account { return x.Author }), err
		}},
		"reviews": {"/repos/o/r/pulls/7/reviews", "user", func(c *gh.Client) ([]gh.Account, error) {
			got, err := c.Reviews(ctx, "o/r", 7)
			return accounts(got, func(x gh.Review) gh.Account { return x.Author }), err
		}},
		"review comments": {"/repos/o/r/pulls/7/comments", "user", func(c *gh.Client) ([]gh.Account, error) {
			got, err := c.ReviewComments(ctx, "o/r", 7)
			return accounts(got, func(x gh.ReviewComment) gh.Account { return x.Author }), err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.route("GET "+tc.path, func(w http.ResponseWriter, _ *http.Request) {
				var page arr
				for _, u := range users {
					page = append(page, obj{tc.field: u})
				}
				writeJSON(w, page)
			})
			got, err := tc.read(gh.NewClient(f.srv.Client(), f.srv.URL))
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("accounts = %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

func accounts[T any](xs []T, of func(T) gh.Account) []gh.Account {
	var out []gh.Account
	for _, x := range xs {
		out = append(out, of(x))
	}
	return out
}
