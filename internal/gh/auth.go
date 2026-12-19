package gh

import (
	"context"
	"fmt"
	"net/http"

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
	atr, err := ghinstallation.NewAppsTransport(http.DefaultTransport, a.AppID, a.PrivateKey)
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
	return NewClient(&http.Client{Transport: itr}, base), nil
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
