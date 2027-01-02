package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

// claudeFiles are the names, of files or directories, that can make the next run
// on a branch execute commands or follow instructions no person has reviewed.
// Only a person may change them. See docs/decisions.md, "Each run is a Job, and
// the agent only changes code".
var claudeFiles = []string{".claude", ".mcp.json"}

func isClaudeFile(path string) bool {
	for part := range strings.SplitSeq(path, "/") {
		for _, name := range claudeFiles {
			if strings.EqualFold(part, name) {
				return true
			}
		}
	}
	return false
}

// checkClaudeFiles refuses the commits up to newSHA that neither oldSHA nor
// baseSHA has, if any of them changes one of claudeFiles itself. A merge that
// takes the base's changes as they are doesn't. repo must be finish's own.
//
// As in checkWriteDir, each commit is judged alone, so that a change a later
// commit undoes still shows.
func checkClaudeFiles(ctx context.Context, g gitRunner, repo, oldSHA, baseSHA, newSHA string) error {
	commits, err := g.run(ctx, repo, "rev-list", "--parents", newSHA, "^"+oldSHA, "^"+baseSHA)
	if err != nil {
		return err
	}
	var found []string
	for line := range strings.Lines(commits) {
		shas := strings.Fields(line)
		paths, err := claudeFilesChangedBy(ctx, g, repo, shas[0], shas[1:])
		if err != nil {
			return fmt.Errorf("refusing to push: can't tell whether commit %s changes .claude/ or .mcp.json: %w", short(shas[0]), err)
		}
		found = append(found, paths...)
	}
	if len(found) == 0 {
		return nil
	}
	slices.Sort(found)
	return fmt.Errorf("refusing to push: this run's commits change %s, but only a person may change .claude/ or .mcp.json, even if a later commit undoes it",
		quotePaths(slices.Compact(found)))
}

// claudeFilesChangedBy returns the paths of claudeFiles that commit changes itself.
func claudeFilesChangedBy(ctx context.Context, g gitRunner, repo, commit string, parents []string) ([]string, error) {
	if len(parents) == 0 {
		return changedClaudeFiles(ctx, g, repo, "--root", "--no-commit-id", commit)
	}
	var found []string
	for _, parent := range parents {
		paths, err := changedClaudeFiles(ctx, g, repo, parent, commit)
		if err != nil {
			return nil, err
		}
		found = append(found, paths...)
	}
	if len(found) == 0 || len(parents) != 2 {
		return found, nil
	}
	// A merge differs from one parent by what it took from the other. What it
	// changes itself is how it differs from git's own merge of the two. Git's
	// combined diff wouldn't do: it hides a merge that drops one side's change.
	merged, err := mergeTree(ctx, g, repo, parents[0], parents[1])
	if err != nil {
		return nil, err
	}
	return changedClaudeFiles(ctx, g, repo, merged, commit)
}

// changedClaudeFiles returns the paths of claudeFiles in what git diff-tree shows
// for args.
func changedClaudeFiles(ctx context.Context, g gitRunner, repo string, args ...string) ([]string, error) {
	changes, err := diffTree(ctx, g, repo, args...)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, c := range changes {
		if isClaudeFile(c.path) {
			found = append(found, c.path)
		}
	}
	return found, nil
}

// mergeTree merges two commits as git would, and returns the resulting tree. A
// file in conflict has conflict markers in it.
func mergeTree(ctx context.Context, g gitRunner, repo, a, b string) (string, error) {
	var out bytes.Buffer
	err := g.stream(ctx, repo, nil, &out, "merge-tree", "--write-tree", "--no-messages", a, b)
	// Exit code 1 means conflicts: the tree is there all the same.
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return "", err
	}
	tree, _, _ := strings.Cut(out.String(), "\n")
	if tree == "" {
		return "", errors.New("git merge-tree gave no tree")
	}
	return tree, nil
}

// quotePaths lists at most ten paths, and says how many more there are.
func quotePaths(paths []string) string {
	const most = 10
	var quoted []string
	for _, p := range paths[:min(len(paths), most)] {
		quoted = append(quoted, fmt.Sprintf("%q", p))
	}
	list := strings.Join(quoted, ", ")
	if more := len(paths) - most; more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return list
}
