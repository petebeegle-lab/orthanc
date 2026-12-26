package gh

import (
	"context"
	"encoding/json"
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

// TreeEntry is one path in a repo's tree at a commit.
type TreeEntry struct {
	Path string `json:"path"`
	Mode string `json:"mode"` // 100644 file, 100755 executable, 120000 symlink, 160000 submodule, 040000 tree
	Type string `json:"type"` // blob, tree or commit
	Size int64  `json:"size"` // bytes, for blobs
}

// maxTree bounds the listing; GitHub truncates a recursive tree well before it.
const maxTree = 8 << 20

// Tree lists every path in repo at the commit sha. A tree GitHub had to
// truncate is an error: the listing would be silently incomplete.
func (c *Client) Tree(ctx context.Context, repo, sha string) ([]TreeEntry, error) {
	u := c.baseURL + "/repos/" + repo + "/git/trees/" + url.PathEscape(sha) + "?recursive=1"
	status, _, body, err := c.get(ctx, u, http.Header{"Accept": {"application/vnd.github+json"}}, maxTree)
	if err != nil {
		return nil, err
	}
	if status < 200 || status > 299 {
		return nil, &HTTPError{Method: "GET", URL: u, Status: status, Message: snippet(body)}
	}
	var t struct {
		Truncated bool        `json:"truncated"`
		Tree      []TreeEntry `json:"tree"`
	}
	if err := json.Unmarshal(body, &t); err != nil {
		return nil, fmt.Errorf("GET %s: %w", u, err)
	}
	if t.Truncated {
		return nil, fmt.Errorf("GET %s: the tree is too large and GitHub truncated it", u)
	}
	return t.Tree, nil
}

// get sends one GET with the given headers and reads at most limit bytes of
// the body, failing if there is more.
func (c *Client) get(ctx context.Context, u string, hdr http.Header, limit int64) (int, http.Header, []byte, error) {
	status, h, body, cut, err := c.getUpTo(ctx, u, hdr, limit)
	if err != nil {
		return 0, nil, nil, err
	}
	// A long error page says nothing about the file: keep the status.
	if cut && status <= 299 {
		return 0, nil, nil, fmt.Errorf("GET %s: %w: over %d bytes", u, ErrTooLarge, limit)
	}
	return status, h, body, nil
}

// getUpTo is get for a body that is still of use when cut: it returns the
// first limit bytes and whether there were more.
func (c *Client) getUpTo(ctx context.Context, u string, hdr http.Header, limit int64) (status int, h http.Header, body []byte, cut bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, nil, false, err
	}
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	for k, v := range hdr {
		req.Header[k] = v
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, false, fmt.Errorf("GET %s: %w", u, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return 0, nil, nil, false, fmt.Errorf("GET %s: read response: %w", u, err)
	}
	if int64(len(body)) > limit {
		return resp.StatusCode, resp.Header, body[:limit], true, nil
	}
	return resp.StatusCode, resp.Header, body, false, nil
}
