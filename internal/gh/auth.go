package gh

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
)

// AppAuth identifies the GitHub App and the organization it acts in.
type AppAuth struct {
	AppID      int64
	PrivateKey []byte // PEM
	Owner      string // the organization the App is installed on
	BaseURL    string // defaults to DefaultBaseURL
}

// NewAppClient returns a client that acts as the App's installation on
// a.Owner. Installation tokens are minted and refreshed as needed.
func NewAppClient(ctx context.Context, a AppAuth) (*Client, error) {
	base := a.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	key, err := normalizeKey(a.PrivateKey)
	if err != nil {
		return nil, err
	}
	atr, err := ghinstallation.NewAppsTransport(http.DefaultTransport, a.AppID, key)
	if err != nil {
		return nil, fmt.Errorf("app key: %w", err)
	}
	atr.BaseURL = base

	var inst struct {
		ID int64 `json:"id"`
	}
	appClient := NewClient(&http.Client{Transport: atr}, base)
	if _, err := appClient.rest(ctx, "GET", "/orgs/"+a.Owner+"/installation", nil, &inst); err != nil {
		return nil, fmt.Errorf("find the App's installation on %s: %w", a.Owner, err)
	}

	itr := ghinstallation.NewFromAppsTransport(atr, inst.ID)
	itr.BaseURL = base
	c := NewClient(&http.Client{Transport: itr}, base)
	c.app = &appInstall{apps: appClient, id: inst.ID, owner: a.Owner}
	return c, nil
}

// appInstall is what an App client needs to act as the App itself (with its
// JWT) rather than as the installation.
type appInstall struct {
	apps  *Client
	id    int64
	owner string
}

// RepoToken mints an installation token that can only write the contents of
// one repository (owner/name). It is the push token an agent Job's finish step
// uses; GitHub expires it after an hour.
func (c *Client) RepoToken(ctx context.Context, repo string) (string, time.Time, error) {
	if c.app == nil {
		return "", time.Time{}, errors.New("minting a repository token needs App credentials")
	}
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || !strings.EqualFold(owner, c.app.owner) {
		return "", time.Time{}, fmt.Errorf("%s is not in %s, the organization this App client acts for", repo, c.app.owner)
	}
	req := map[string]any{
		"repositories": []string{name},
		"permissions":  map[string]string{"contents": "write"},
	}
	var resp struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	path := fmt.Sprintf("/app/installations/%d/access_tokens", c.app.id)
	if _, err := c.app.apps.rest(ctx, "POST", path, req, &resp); err != nil {
		return "", time.Time{}, fmt.Errorf("mint a push token for %s: %w", repo, err)
	}
	return resp.Token, resp.ExpiresAt, nil
}

// Identity is the App's bot user, as commits should name it.
type Identity struct {
	Login string // e.g. orthanc-petebeegle-labs[bot]
	Email string // the noreply address GitHub links to the bot
}

// BotIdentity returns the App's bot user.
func (c *Client) BotIdentity(ctx context.Context) (Identity, error) {
	if c.app == nil {
		return Identity{}, errors.New("the bot identity needs App credentials")
	}
	var app struct {
		Slug string `json:"slug"`
	}
	if _, err := c.app.apps.rest(ctx, "GET", "/app", nil, &app); err != nil {
		return Identity{}, fmt.Errorf("read the App: %w", err)
	}
	login := app.Slug + "[bot]"
	var user struct {
		ID int64 `json:"id"`
	}
	if _, err := c.rest(ctx, "GET", "/users/"+login, nil, &user); err != nil {
		return Identity{}, fmt.Errorf("read the bot user: %w", err)
	}
	return Identity{Login: login, Email: fmt.Sprintf("%d+%s@users.noreply.github.com", user.ID, login)}, nil
}

// NewTokenClient returns a client that sends token as a bearer token. It is
// for `orthanc setup` run by a person with their own token.
func NewTokenClient(token, baseURL string) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return NewClient(&http.Client{Transport: bearer{token: token, next: http.DefaultTransport}}, baseURL)
}

type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}

var pemBlock = regexp.MustCompile(`^-----BEGIN ([A-Z ]+)-----(.*?)-----END ([A-Z ]+)-----$`)

// normalizeKey restores a PEM key whose line breaks became spaces, as
// happens when it is pasted into a single-line field, and refuses keys that
// can't be a GitHub App's.
func normalizeKey(raw []byte) ([]byte, error) {
	s := strings.TrimSpace(string(raw))
	m := pemBlock.FindStringSubmatch(strings.ReplaceAll(s, "\n", " "))
	if m == nil {
		return raw, nil // not PEM at all; let the parser report it
	}
	kind := m[1]
	switch kind {
	case "RSA PRIVATE KEY", "PRIVATE KEY":
	default:
		return nil, fmt.Errorf("app key: this is a %q key, not a GitHub App private key "+
			"(download one from the App's settings page; it begins -----BEGIN RSA PRIVATE KEY-----)", kind)
	}
	body := strings.Fields(m[2])
	return []byte("-----BEGIN " + kind + "-----\n" + strings.Join(body, "\n") + "\n-----END " + kind + "-----\n"), nil
}
