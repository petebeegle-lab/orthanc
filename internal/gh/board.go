package gh

import (
	"context"
	"slices"
	"time"
)

// Board is a Projects board as orthanc sees it.
type Board struct {
	ID     string
	Title  string
	Status StatusField
	Cards  []Card
	// Unreadable counts the items GitHub returned without their content, because
	// the App may not see it. Any of them could be an issue's card.
	Unreadable int
	// Incomplete is true when the pages don't add up to the board's item count:
	// a card moved between two requests can be on neither page.
	Incomplete bool
}

// StatusField is the board's single-select Status field. Its options are the
// lanes. ID is empty when the board has no Status field.
type StatusField struct {
	ID      string
	Options []Option
}

// Option is one Status option. Color and Description are required by the API
// whenever options are written, so they are kept to be sent back unchanged.
type Option struct {
	ID          string `json:"id,omitempty"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

// OptionID returns the ID of the option named name, or "".
func (s StatusField) OptionID(name string) string {
	for _, o := range s.Options {
		if o.Name == name {
			return o.ID
		}
	}
	return ""
}

// Card is one issue on the board. Draft issues and pull requests are skipped.
type Card struct {
	ItemID   string
	Lane     string // the Status option's name; "" when unset
	Issue    Issue
	LastMove *Move // the latest Status change on this board; nil if none
}

// Account is who wrote or did something. It is the zero Account for a deleted
// user, whom GitHub no longer names.
type Account struct {
	Login string // GraphQL leaves out the "[bot]" that REST puts after a bot's
	Bot   bool   // GitHub says it is an App's bot, which a person can't choose
}

// Issue is the part of an issue the poller needs every cycle. Full comment
// bodies are fetched separately, only when a run needs them.
type Issue struct {
	Repo         string // owner/name
	Number       int
	Title        string
	Body         string
	Author       Account
	State        string // OPEN or CLOSED
	CloseReason  string // GitHub's, such as COMPLETED or NOT_PLANNED; only Client.Issue sets it
	CommentCount int
	LastComment  *CommentRef
}

// CommentRef identifies a comment without its body.
type CommentRef struct {
	ID        int64
	Author    Account
	CreatedAt time.Time
}

// Move is a change of the card's Status, from the issue's timeline.
type Move struct {
	Actor     Account
	From, To  string
	At        time.Time
	Automated bool
}

const readBoardQuery = `query ReadBoard($owner: String!, $number: Int!, $after: String) {
  organization(login: $owner) {
    projectV2(number: $number) {
      id
      title
      field(name: "Status") {
        ... on ProjectV2SingleSelectField { id options { id name color description } }
      }
      items(first: 50, after: $after) {
        totalCount
        pageInfo { hasNextPage endCursor }
        nodes {
          id
          fieldValueByName(name: "Status") {
            ... on ProjectV2ItemFieldSingleSelectValue { name optionId }
          }
          content {
            __typename
            ... on Issue {
              number
              title
              body
              state
              author { __typename login }
              repository { nameWithOwner }
              comments(last: 1) { totalCount nodes { databaseId createdAt author { __typename login } } }
              timelineItems(last: 10, itemTypes: [PROJECT_V2_ITEM_STATUS_CHANGED_EVENT]) {
                nodes {
                  ... on ProjectV2ItemStatusChangedEvent {
                    createdAt previousStatus status wasAutomated
                    actor { __typename login }
                    project { id }
                  }
                }
              }
            }
          }
        }
      }
    }
  }
}`

// login is a user as GraphQL or REST gives it. Each names the account's type in
// its own field, which is empty where it wasn't asked for.
type login struct {
	Login    string `json:"login"`
	Typename string `json:"__typename"` // GraphQL
	Type     string `json:"type"`       // REST
}

type readBoardData struct {
	Organization struct {
		ProjectV2 *struct {
			ID    string `json:"id"`
			Title string `json:"title"`
			Field *struct {
				ID      string   `json:"id"`
				Options []Option `json:"options"`
			} `json:"field"`
			Items struct {
				TotalCount int `json:"totalCount"`
				PageInfo   struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
				Nodes []struct {
					ID               string `json:"id"`
					FieldValueByName *struct {
						Name string `json:"name"`
					} `json:"fieldValueByName"`
					Content *struct {
						Typename   string `json:"__typename"`
						Number     int    `json:"number"`
						Title      string `json:"title"`
						Body       string `json:"body"`
						State      string `json:"state"`
						Author     *login `json:"author"`
						Repository struct {
							NameWithOwner string `json:"nameWithOwner"`
						} `json:"repository"`
						Comments struct {
							TotalCount int `json:"totalCount"`
							Nodes      []struct {
								DatabaseID int64     `json:"databaseId"`
								CreatedAt  time.Time `json:"createdAt"`
								Author     *login    `json:"author"`
							} `json:"nodes"`
						} `json:"comments"`
						TimelineItems struct {
							Nodes []struct {
								CreatedAt      time.Time `json:"createdAt"`
								PreviousStatus string    `json:"previousStatus"`
								Status         string    `json:"status"`
								WasAutomated   bool      `json:"wasAutomated"`
								Actor          *login    `json:"actor"`
								Project        *struct {
									ID string `json:"id"`
								} `json:"project"`
							} `json:"nodes"`
						} `json:"timelineItems"`
					} `json:"content"`
				} `json:"nodes"`
			} `json:"items"`
		} `json:"projectV2"`
	} `json:"organization"`
}

// ReadBoard reads an organization's board and every issue card on it.
func (c *Client) ReadBoard(ctx context.Context, owner string, number int) (Board, error) {
	var b Board
	var after any
	seen := map[string]bool{} // item IDs
	var totals []int          // the item count each page gave
	for {
		var d readBoardData
		vars := map[string]any{"owner": owner, "number": number, "after": after}
		if err := c.graphql(ctx, "ReadBoard", readBoardQuery, vars, &d); err != nil {
			return Board{}, err
		}
		p := d.Organization.ProjectV2
		if p == nil {
			return Board{}, &NoBoardError{Owner: owner, Number: number}
		}
		b.ID, b.Title = p.ID, p.Title
		if p.Field != nil {
			b.Status = StatusField{ID: p.Field.ID, Options: p.Field.Options}
		}
		totals = append(totals, p.Items.TotalCount)
		for _, n := range p.Items.Nodes {
			seen[n.ID] = true
			if n.Content == nil {
				b.Unreadable++
				continue
			}
			if n.Content.Typename != "Issue" {
				continue
			}
			ct := n.Content
			card := Card{ItemID: n.ID}
			if n.FieldValueByName != nil {
				card.Lane = n.FieldValueByName.Name
			}
			card.Issue = Issue{
				Repo:         ct.Repository.NameWithOwner,
				Number:       ct.Number,
				Title:        ct.Title,
				Body:         ct.Body,
				Author:       accountOf(ct.Author),
				State:        ct.State,
				CommentCount: ct.Comments.TotalCount,
			}
			if k := len(ct.Comments.Nodes); k > 0 {
				lc := ct.Comments.Nodes[k-1]
				card.Issue.LastComment = &CommentRef{ID: lc.DatabaseID, Author: accountOf(lc.Author), CreatedAt: lc.CreatedAt}
			}
			// The timeline holds Status changes from every board the issue is
			// on; keep the latest one on this board.
			for i := len(ct.TimelineItems.Nodes) - 1; i >= 0; i-- {
				ev := ct.TimelineItems.Nodes[i]
				if ev.Project == nil || ev.Project.ID != p.ID {
					continue
				}
				card.LastMove = &Move{Actor: accountOf(ev.Actor), From: ev.PreviousStatus, To: ev.Status, At: ev.CreatedAt, Automated: ev.WasAutomated}
				break
			}
			b.Cards = append(b.Cards, card)
		}
		if !p.Items.PageInfo.HasNextPage {
			// Every page's count, not just the last: an item removed meanwhile
			// could hide one that was missed.
			b.Incomplete = slices.ContainsFunc(totals, func(n int) bool { return n != len(seen) })
			return b, nil
		}
		after = p.Items.PageInfo.EndCursor
	}
}

// NoBoardError means the organization has no board with that number, or the
// credentials can't see it.
type NoBoardError struct {
	Owner  string
	Number int
}

func (e *NoBoardError) Error() string {
	return "no board " + e.Owner + "#" + itoa(e.Number) + " (missing, or not visible to these credentials)"
}

const moveCardMutation = `mutation MoveCard($project: ID!, $item: ID!, $field: ID!, $option: String!) {
  updateProjectV2ItemFieldValue(input: {projectId: $project, itemId: $item, fieldId: $field, value: {singleSelectOptionId: $option}}) {
    projectV2Item { id }
  }
}`

// MoveCard sets a card's Status to the option with optionID.
func (c *Client) MoveCard(ctx context.Context, projectID, itemID, fieldID, optionID string) error {
	vars := map[string]any{"project": projectID, "item": itemID, "field": fieldID, "option": optionID}
	return c.graphql(ctx, "MoveCard", moveCardMutation, vars, nil)
}

func accountOf(l *login) Account {
	if l == nil {
		return Account{} // deleted ("ghost") users have no author
	}
	return Account{Login: l.Login, Bot: l.Typename == "Bot" || l.Type == "Bot"}
}
