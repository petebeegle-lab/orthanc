package gh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// maxFile is the most FileAt reads: settings and prompts are small, and the
// text goes into a ConfigMap.
const maxFile = 256 << 10

// Why FileAt can never return a path's contents at a commit, however often it
// is asked. Any other error may pass.
var (
	ErrTooLarge = errors.New("larger than orthanc reads")
	ErrNotFile  = errors.New("not a file")
)

type etagged struct{ etag, sha string }

// HeadSHA returns the commit SHA at the head of branch. It sends the last
// ETag it saw, so an unchanged branch is a 304, which GitHub does not count
// against the rate limit. The cache is in memory: after a restart the first
// call is simply unconditional.
func (c *Client) HeadSHA(ctx context.Context, repo, branch string) (string, error) {
	u := c.baseURL + "/repos/" + repo + "/commits/" + url.PathEscape(branch)
	cacheKey := repo + "@" + branch
	c.mu.Lock()
	prev := c.heads[cacheKey]
	c.mu.Unlock()

	hdr := http.Header{"Accept": {"application/vnd.github.sha"}}
	if prev.etag != "" {
		hdr.Set("If-None-Match", prev.etag)
	}
	status, h, body, err := c.get(ctx, u, hdr, 1<<10)
	if err != nil {
		return "", err
	}
	switch {
	case status == http.StatusNotModified && prev.sha != "":
		return prev.sha, nil
	case status < 200 || status > 299:
		return "", &HTTPError{Method: "GET", URL: u, Status: status, Message: snippet(body)}
	}
	sha := strings.TrimSpace(string(body))
	if sha == "" {
		return "", fmt.Errorf("GET %s: empty response", u)
	}
	c.mu.Lock()
	if c.heads == nil {
		c.heads = map[string]etagged{}
	}
	c.heads[cacheKey] = etagged{etag: h.Get("ETag"), sha: sha}
	c.mu.Unlock()
	return sha, nil
}

// FileAt returns the raw contents of path in repo at the commit ref. found is
// false when the file does not exist there. An error wrapping ErrTooLarge or
// ErrNotFile is about the path itself, so asking again at ref won't help.
func (c *Client) FileAt(ctx context.Context, repo, ref, path string) (data []byte, found bool, err error) {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	u := c.baseURL + "/repos/" + repo + "/contents/" + strings.Join(segs, "/") + "?" + url.Values{"ref": {ref}}.Encode()
	status, h, body, err := c.get(ctx, u, http.Header{"Accept": {"application/vnd.github.raw"}}, maxFile)
	if err != nil {
		return nil, false, err
	}
	switch {
	case status == http.StatusNotFound:
		return nil, false, nil
	case status < 200 || status > 299:
		return nil, false, &HTTPError{Method: "GET", URL: u, Status: status, Message: snippet(body)}
	case strings.HasPrefix(h.Get("Content-Type"), "application/json"):
		// A file comes back as the raw type, even a .json one. A directory
		// ignores the Accept header and is listed as JSON.
		return nil, false, fmt.Errorf("GET %s: %w", u, ErrNotFile)
	}
	return body, true, nil
}

// get sends one GET with the given headers and reads at most limit bytes of
// the body, failing if there is more.
func (c *Client) get(ctx context.Context, u string, hdr http.Header, limit int64) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	for k, v := range hdr {
		req.Header[k] = v
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("GET %s: %w", u, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return 0, nil, nil, fmt.Errorf("GET %s: read response: %w", u, err)
	}
	if int64(len(body)) > limit {
		if resp.StatusCode > 299 {
			// A long error page says nothing about the file: keep the status.
			return resp.StatusCode, resp.Header, body[:limit], nil
		}
		return 0, nil, nil, fmt.Errorf("GET %s: %w: over %d bytes", u, ErrTooLarge, limit)
	}
	return resp.StatusCode, resp.Header, body, nil
}
