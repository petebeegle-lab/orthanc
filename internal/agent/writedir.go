package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
)

// checkWriteDir refuses the commits in oldSHA..newSHA unless every one of them
// changes only regular files under dir and Markdown files at the root, and none
// of the files that steer later runs. repo must be finish's own.
//
// Each commit is compared with its own parent. The end state alone would hide a
// change that a later commit undoes, and comparing with the base's tip would
// blame the run for what was merged there meanwhile.
func checkWriteDir(ctx context.Context, g gitRunner, repo, oldSHA, newSHA, dir string) error {
	commits, err := g.run(ctx, repo, "rev-list", "--parents", oldSHA+".."+newSHA)
	if err != nil {
		return err
	}
	for line := range strings.Lines(commits) {
		shas := strings.Fields(line)
		switch len(shas) {
		case 2:
		case 1:
			return fmt.Errorf("refusing to push: commit %s has no parent", short(shas[0]))
		default:
			return fmt.Errorf("refusing to push: commit %s is a merge, which this run may not make", short(shas[0]))
		}
		changes, err := diffTree(ctx, g, repo, shas[1], shas[0])
		if err != nil {
			return err
		}
		if err := checkChanges(changes, dir); err != nil {
			return fmt.Errorf("refusing to push: commit %s %w", short(shas[0]), err)
		}
	}
	return nil
}

func checkChanges(changes []change, dir string) error {
	for _, c := range changes {
		if err := checkPath(c.path, dir); err != nil {
			return err
		}
		if !regularOrAbsent(c.oldMode) || !regularOrAbsent(c.newMode) {
			return fmt.Errorf("changes %q, which is a symlink or a submodule, not a regular file", c.path)
		}
	}
	return nil
}

// change is one path that differs between two trees. A mode is "000000" where
// the path is absent.
type change struct{ path, oldMode, newMode string }

// diffTree returns what git diff-tree shows for args: two trees or commits, or
// --root and a commit.
func diffTree(ctx context.Context, g gitRunner, repo string, args ...string) ([]change, error) {
	// Without renames, a move is a delete and an add, so both paths show.
	diff, err := g.run(ctx, repo, append([]string{"diff-tree", "-r", "-z", "--raw", "--no-renames", "--ignore-submodules=none"}, args...)...)
	if err != nil || diff == "" {
		return nil, err
	}
	// For each change: ":<old mode> <new mode> <old sha> <new sha> <status>", NUL,
	// the path, NUL.
	fields := strings.Split(strings.TrimSuffix(diff, "\x00"), "\x00")
	if len(fields)%2 != 0 {
		return nil, errors.New("git diff-tree's output can't be read")
	}
	var changes []change
	for i := 0; i < len(fields); i += 2 {
		info := strings.Fields(strings.TrimPrefix(fields[i], ":"))
		if len(info) != 5 {
			return nil, errors.New("git diff-tree's output can't be read")
		}
		changes = append(changes, change{path: fields[i+1], oldMode: info[0], newMode: info[1]})
	}
	return changes, nil
}

func regularOrAbsent(mode string) bool {
	return mode == "100644" || mode == "100755" || mode == "000000"
}

// checkPath applies the refusals first, so that no value of dir can allow what
// they cover.
func checkPath(path, dir string) error {
	if !fs.ValidPath(path) {
		return fmt.Errorf("changes %q, which is not a clean path", path)
	}
	parts := strings.Split(path, "/")
	for _, part := range parts {
		for _, name := range []string{"AGENTS.md", "CLAUDE.md", "CLAUDE.local.md", ".claude"} {
			if strings.EqualFold(part, name) {
				return fmt.Errorf("changes %q, but this run may not change %s anywhere", path, name)
			}
		}
	}
	if strings.EqualFold(parts[0], "skills") {
		return fmt.Errorf("changes %q, but this run may not change skills/", path)
	}
	if strings.HasPrefix(path, dir+"/") || len(parts) == 1 && strings.HasSuffix(path, ".md") {
		return nil
	}
	return fmt.Errorf("changes %q, but this run may change only %s/ and Markdown files at the root", path, dir)
}
