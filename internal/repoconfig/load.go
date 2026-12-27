package repoconfig

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
)

// Source reads a repo from GitHub. Every read is of the default branch's
// head commit and never of an agent's branch.
type Source interface {
	DefaultBranch(ctx context.Context, repo string) (string, error)
	HeadSHA(ctx context.Context, repo, branch string) (string, error)
	FileAt(ctx context.Context, repo, sha, path string) (data []byte, found bool, err error)
}

// Loaded is a repo's settings as of one commit.
type Loaded struct {
	SHA      string // the default branch's head the settings were read at
	Settings Settings
	// Prompts holds each lane's repo prompt text, for the prompt files found.
	Prompts map[lane.Lane]string
	// MissingPrompts lists configured prompt files that do not exist.
	MissingPrompts []string
	// Err is why the file is invalid. Nothing should launch while it is set.
	Err error
}

// Loader reads and caches repo settings. The cache holds only what a commit
// fixes, so it is not state: after a restart the first Load reads again.
type Loader struct {
	src   Source
	mu    sync.Mutex
	cache map[string]Loaded // by repo, for the last SHA seen
}

// NewLoader returns a Loader that reads from src.
func NewLoader(src Source) *Loader {
	return &Loader{src: src, cache: map[string]Loaded{}}
}

// Load returns repo's settings at the head of its default branch. A missing
// file is the defaults, and an invalid one is a Loaded with Err set. The error
// return is for failing to reach GitHub, in which case nothing is known.
// Files are fetched once per head SHA; a poll where the head has not moved
// costs one conditional request.
func (l *Loader) Load(ctx context.Context, repo string) (Loaded, error) {
	branch, err := l.src.DefaultBranch(ctx, repo)
	if err != nil {
		return Loaded{}, fmt.Errorf("read %s's default branch: %w", repo, err)
	}
	sha, err := l.src.HeadSHA(ctx, repo, branch)
	if err != nil {
		return Loaded{}, fmt.Errorf("read the head of %s@%s: %w", repo, branch, err)
	}
	l.mu.Lock()
	cached, ok := l.cache[strings.ToLower(repo)]
	l.mu.Unlock()
	if ok && cached.SHA == sha {
		return cached, nil
	}
	out, err := l.read(ctx, repo, sha)
	if err != nil {
		return Loaded{}, err
	}
	l.mu.Lock()
	l.cache[strings.ToLower(repo)] = out
	l.mu.Unlock()
	return out, nil
}

func (l *Loader) read(ctx context.Context, repo, sha string) (Loaded, error) {
	out := Loaded{SHA: sha}
	data, found, err := l.src.FileAt(ctx, repo, sha, Path)
	if unusable(err) {
		out.Err = fmt.Errorf("%s: %w", Path, err)
		return out, nil
	}
	if err != nil {
		return Loaded{}, fmt.Errorf("read %s at %s: %w", Path, sha, err)
	}
	if !found {
		return out, nil
	}
	s, err := Parse(data)
	if err != nil {
		out.Err = err
		return out, nil
	}
	out.Settings = s
	for _, ln := range []lane.Lane{lane.Refining, lane.Planning, lane.Building} {
		p := s.Lanes[ln].Prompt
		if p == "" {
			continue
		}
		text, found, err := l.src.FileAt(ctx, repo, sha, p)
		if unusable(err) {
			out.Err = fmt.Errorf("prompt %s: %w", p, err)
			return out, nil
		}
		if err != nil {
			return Loaded{}, fmt.Errorf("read %s at %s: %w", p, sha, err)
		}
		if !found || strings.TrimSpace(string(text)) == "" {
			out.MissingPrompts = append(out.MissingPrompts, p)
			continue
		}
		if out.Prompts == nil {
			out.Prompts = map[lane.Lane]string{}
		}
		out.Prompts[ln] = strings.TrimSpace(string(text))
	}
	return out, nil
}

// unusable reports whether err is the repo's own mistake, which only a new
// commit can fix, rather than a failure to reach GitHub.
func unusable(err error) bool {
	return errors.Is(err, gh.ErrTooLarge) || errors.Is(err, gh.ErrNotFile)
}
