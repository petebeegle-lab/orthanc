// Package gh is orthanc's GitHub client: the GraphQL calls for Projects
// boards and the few REST calls for labels and comments. It uses net/http
// directly, so tests can point it at an httptest server.
package gh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

// DefaultBaseURL is GitHub's API root. GraphQL lives at DefaultBaseURL+"/graphql".
const DefaultBaseURL = "https://api.github.com"

// Client talks to GitHub. Its http.Client carries the authentication.
type Client struct {
	http    *http.Client
	baseURL string
	app     *appInstall // set for clients made by NewAppClient

	mu    sync.Mutex
	heads map[string]etagged // branch head ETags by repo@branch; a cache, see HeadSHA
}

// NewClient returns a client using hc for every request. baseURL is the API
// root; pass DefaultBaseURL for github.com.
func NewClient(hc *http.Client, baseURL string) *Client {
	return &Client{http: hc, baseURL: strings.TrimRight(baseURL, "/")}
}

type gqlRequest struct {
	Query         string         `json:"query"`
	OperationName string         `json:"operationName"`
	Variables     map[string]any `json:"variables,omitempty"`
}

type gqlError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// GraphQLError is a GraphQL call that GitHub answered with errors.
type GraphQLError struct {
	Op       string
	Message  string
	NotFound bool // every error says that something the call names isn't there
}

func (e *GraphQLError) Error() string { return e.Op + ": " + e.Message }

// graphql runs one named operation and decodes its "data" into out.
func (c *Client) graphql(ctx context.Context, op, query string, vars map[string]any, out any) error {
	body, err := json.Marshal(gqlRequest{Query: query, OperationName: op, Variables: vars})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/graphql", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("%s: read response: %w", op, err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d: %s", op, resp.StatusCode, snippet(raw))
	}
	var env struct {
		Data   json.RawMessage `json:"data"`
		Errors []gqlError      `json:"errors"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("%s: decode response: %w", op, err)
	}
	if len(env.Errors) > 0 {
		msgs := make([]string, len(env.Errors))
		notFound := true
		for i, e := range env.Errors {
			msgs[i] = e.Message
			notFound = notFound && e.Type == "NOT_FOUND"
		}
		return &GraphQLError{Op: op, Message: strings.Join(msgs, "; "), NotFound: notFound}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("%s: decode data: %w", op, err)
	}
	return nil
}

// rest sends one REST request. A non-nil in is sent as JSON; a non-nil out
// receives the JSON response. It returns the response headers for pagination.
func (c *Client) rest(ctx context.Context, method, url string, in, out any) (http.Header, error) {
	if !strings.HasPrefix(url, "http") {
		url = c.baseURL + url
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%s %s: read response: %w", method, url, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		msg := e.Message
		if msg == "" {
			msg = snippet(raw)
		}
		return nil, &HTTPError{Method: method, URL: url, Status: resp.StatusCode, Message: msg, RateLimited: rateLimited(resp, msg)}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return nil, fmt.Errorf("%s %s: decode response: %w", method, url, err)
		}
	}
	return resp.Header, nil
}

// HTTPError is a REST call that GitHub answered with a non-2xx status.
type HTTPError struct {
	Method, URL string
	Status      int
	Message     string
	RateLimited bool // the same call can work later
}

// rateLimited reports whether a failed call hit a rate limit. GitHub can answer
// 403 for one, and doesn't always send a header that says so.
func rateLimited(resp *http.Response, msg string) bool {
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return true
	case http.StatusForbidden:
		return resp.Header.Get("Retry-After") != "" || resp.Header.Get("X-RateLimit-Remaining") == "0" ||
			strings.Contains(strings.ToLower(msg), "rate limit")
	}
	return false
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("%s %s: HTTP %d: %s", e.Method, e.URL, e.Status, e.Message)
}

// IsNotFound reports whether err is a REST 404 or GraphQL's NOT_FOUND.
func IsNotFound(err error) bool {
	var he *HTTPError
	var ge *GraphQLError
	return errors.As(err, &he) && he.Status == http.StatusNotFound || errors.As(err, &ge) && ge.NotFound
}

// IsRefused reports whether err is a REST answer that trying again won't change:
// 403, unless it is a rate limit, 404, 410 or 422.
func IsRefused(err error) bool {
	var he *HTTPError
	if !errors.As(err, &he) || he.RateLimited {
		return false
	}
	switch he.Status {
	case http.StatusForbidden, http.StatusNotFound, http.StatusGone, http.StatusUnprocessableEntity:
		return true
	}
	return false
}

// nextLink returns the rel="next" URL of a Link header, or "".
func nextLink(h http.Header) string {
	for _, part := range strings.Split(h.Get("Link"), ",") {
		segs := strings.Split(strings.TrimSpace(part), ";")
		if len(segs) < 2 {
			continue
		}
		for _, s := range segs[1:] {
			if strings.TrimSpace(s) == `rel="next"` {
				return strings.Trim(strings.TrimSpace(segs[0]), "<>")
			}
		}
	}
	return ""
}

func snippet(b []byte) string {
	const limit = 200
	s := strings.TrimSpace(string(b))
	if len(s) > limit {
		return s[:limit] + "…"
	}
	return s
}
