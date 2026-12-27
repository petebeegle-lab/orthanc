// Package labcontext reads the lab's shared context repository: the files
// every run is given, read-only, beside its issue. See docs/decisions.md,
// "Runs get the lab's shared context".
package labcontext

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

// MaxBytes is the most file content one run is given, leaving room in the
// run's ConfigMap for the issue and the diff.
const MaxBytes = 256 << 10

// ErrOverBudget means the files that must be delivered are larger than
// MaxBytes. Retro pages never cause it: they are left out instead.
var ErrOverBudget = errors.New("the lab context is over its size budget")

// Source reads a repo from GitHub, always at a commit of its default branch.
type Source interface {
	DefaultBranch(ctx context.Context, repo string) (string, error)
	HeadSHA(ctx context.Context, repo, branch string) (string, error)
	Tree(ctx context.Context, repo, sha string) ([]gh.TreeEntry, error)
	FileAt(ctx context.Context, repo, sha, path string) (data []byte, found bool, err error)
}

// File is one file to deliver.
type File struct {
	// Path is "lab/..." (under /context) or "skills/..." (under the agent's
	// ~/.claude/skills, with the "skills/" prefix removed there).
	Path  string
	Data  []byte
	Exec  bool
	Skill bool
}

// Loaded is the context for one target repo at one commit.
type Loaded struct {
	SHA   string
	Files []File // sorted by Path
	Bytes int
	// LeftOut are the retro pages that didn't fit, as paths in the context
	// repo, newest first.
	LeftOut []string
}

// Loader reads and caches the context repo. The cache holds only what one
// commit fixes, so it is not state: after a restart the first Load reads again.
type Loader struct {
	src  Source
	repo string

	mu      sync.Mutex
	sha     string
	tree    []gh.TreeEntry
	content map[string][]byte
}

// NewLoader returns a Loader for the context repo (owner/name).
func NewLoader(src Source, repo string) *Loader {
	return &Loader{src: src, repo: repo}
}

// Repo is the context repo's owner/name.
func (l *Loader) Repo() string { return l.repo }

// Load returns the context for target (owner/name) from the head of the
// context repo's default branch. The tree is read once per commit and each file
// once; a poll where nothing moved costs one conditional request.
func (l *Loader) Load(ctx context.Context, target string) (Loaded, error) {
	branch, err := l.src.DefaultBranch(ctx, l.repo)
	if err != nil {
		return Loaded{}, fmt.Errorf("read %s's default branch: %w", l.repo, err)
	}
	sha, err := l.src.HeadSHA(ctx, l.repo, branch)
	if err != nil {
		return Loaded{}, fmt.Errorf("read the head of %s@%s: %w", l.repo, branch, err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sha != sha {
		tree, err := l.src.Tree(ctx, l.repo, sha)
		if err != nil {
			return Loaded{}, fmt.Errorf("list %s at %s: %w", l.repo, sha, err)
		}
		l.sha, l.tree, l.content = sha, tree, map[string][]byte{}
	}
	_, name, _ := strings.Cut(target, "/")
	picked, leftOut, err := fit(selectFiles(l.tree, name))
	if err != nil {
		return Loaded{}, err
	}
	out := Loaded{SHA: sha, LeftOut: leftOut}
	for _, p := range picked {
		data, ok := l.content[p.src]
		if !ok {
			var found bool
			data, found, err = l.src.FileAt(ctx, l.repo, sha, p.src)
			if err != nil {
				return Loaded{}, fmt.Errorf("read %s at %s: %w", p.src, sha, err)
			}
			if !found {
				return Loaded{}, fmt.Errorf("%s is in the tree of %s but cannot be read", p.src, sha)
			}
			l.content[p.src] = data
		}
		out.Bytes += len(data)
		out.Files = append(out.Files, File{Path: p.dest, Data: data, Exec: p.exec, Skill: p.skill})
	}
	if out.Bytes > MaxBytes {
		return Loaded{}, fmt.Errorf("%w: %d bytes read, the budget is %d", ErrOverBudget, out.Bytes, MaxBytes)
	}
	return out, nil
}

type pick struct {
	src, dest   string
	size        int64
	exec, skill bool
	retro       bool // under the target repo's retros/, so it may be left out
}

// date is the YYYY-MM-DD that starts the file's name, or "" without a valid
// one, which sorts before every date.
func (p pick) date() string {
	name := path.Base(p.src)
	if len(name) < len(time.DateOnly) {
		return ""
	}
	day := name[:len(time.DateOnly)]
	if _, err := time.Parse(time.DateOnly, day); err != nil {
		return ""
	}
	return day
}

// fit applies the budget to picked. Every file must fit except the retro
// pages, which take what room is left, newest first: a page that doesn't fit is
// skipped, so a huge one can't push out the rest. It returns the files to
// deliver, sorted by dest, and the source paths of the pages left out.
func fit(picked []pick) (keep []pick, leftOut []string, err error) {
	var retros []pick
	var total int64
	for _, p := range picked {
		if p.retro {
			retros = append(retros, p)
			continue
		}
		total += p.size
		keep = append(keep, p)
	}
	if total > MaxBytes {
		return nil, nil, fmt.Errorf("%w: %d bytes must be delivered, the budget is %d", ErrOverBudget, total, MaxBytes)
	}
	slices.SortFunc(retros, func(a, b pick) int {
		return cmp.Or(cmp.Compare(b.date(), a.date()), cmp.Compare(a.src, b.src))
	})
	for _, p := range retros {
		if total+p.size > MaxBytes {
			leftOut = append(leftOut, p.src)
			continue
		}
		total += p.size
		keep = append(keep, p)
	}
	slices.SortFunc(keep, func(a, b pick) int { return cmp.Compare(a.dest, b.dest) })
	return keep, leftOut, nil
}

// selectFiles chooses what a run on the repo called name is given: the root
// Markdown files, name's own directory, and skills/. Other repos' directories,
// symlinks and submodules are left out.
func selectFiles(tree []gh.TreeEntry, name string) []pick {
	var out []pick
	for _, e := range tree {
		if e.Type != "blob" || (e.Mode != "100644" && e.Mode != "100755") {
			continue
		}
		p := pick{src: e.Path, size: e.Size, exec: e.Mode == "100755"}
		first, rest, nested := strings.Cut(e.Path, "/")
		switch {
		case !nested && strings.HasSuffix(strings.ToLower(e.Path), ".md"):
			p.dest = "lab/" + e.Path
		case nested && name != "" && strings.EqualFold(first, name):
			p.dest = "lab/" + name + "/" + rest
			p.retro = strings.HasPrefix(rest, "retros/")
		case nested && first == "skills":
			p.dest, p.skill = e.Path, true
		default:
			continue
		}
		out = append(out, p)
	}
	return out
}
