package agent

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

// saveTimeout bounds what the claude step does with a stopped run's changes,
// which must not use up the time finish needs.
const saveTimeout = 30 * time.Second

// saveUnfinished commits what a stopped run left uncommitted, on top of its own
// commits, and records in st the commit, that changes are lost, or both. limit
// names the limit that stopped the run.
//
// Git runs commands named in the clone's config, which the agent can write. So
// only the claude step may call this: finish holds the push token.
func saveUnfinished(ctx context.Context, cfg Config, st *agentrun.ClaudeStatus, limit string, log io.Writer) {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(cfg.SaveTimeout, saveTimeout))
	defer cancel()
	dirty, err := uncommitted(ctx, cfg.RepoDir)
	if err == nil && !dirty {
		return
	}
	if err == nil {
		var leftOut []string
		st.Saved, leftOut, err = commitAll(ctx, cfg, limit, log)
		st.Uncommitted = len(leftOut) > 0
		for _, what := range leftOut {
			// Quoted: the agent chose the name.
			_, _ = fmt.Fprintf(log, "not saved: %q\n", what)
		}
	}
	if err != nil {
		// When even the check failed there may be nothing to lose, but saying
		// nothing could hide that there was.
		st.Uncommitted = true
		_, _ = fmt.Fprintf(log, "save the uncommitted changes: %v\n", err)
	}
}

// commitAll commits everything in the clone that isn't ignored and that git can
// add. It returns the commit and what was left out. It fails when there is nothing
// to commit. It uses an index of its own, so neither a lock left by a killed git
// command nor what the agent had staged matters. A merge the agent had begun is
// concluded with both its parents.
func commitAll(ctx context.Context, cfg Config, limit string, log io.Writer) (sha string, leftOut []string, err error) {
	dir, err := os.MkdirTemp("", "save-*")
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	g := gitRunner{env: append(gitEnv(""), "GIT_INDEX_FILE="+filepath.Join(dir, "index"))}
	if _, err := g.run(ctx, cfg.RepoDir, "read-tree", "HEAD"); err != nil {
		return "", nil, err
	}
	_, err = g.run(ctx, cfg.RepoDir, "-c", "core.fsmonitor=false", "add", "-A", "--ignore-errors")
	// Exit code 1 means that git couldn't add some paths and staged the others. A
	// real failure is 128, and leaves no index to use.
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && exit.ExitCode() == 1 {
		_, _ = fmt.Fprintf(log, "save the uncommitted changes: %v\n", err)
	} else if err != nil {
		return "", nil, err
	}
	staged, leftOut, err := afterAdd(ctx, g, cfg.RepoDir)
	if err == nil && !staged {
		err = errors.New("git could add none of them")
	}
	if err != nil {
		return "", leftOut, err
	}
	body := "The run was stopped at " + limit + " before it committed these changes.\nNobody has checked them: the code may not build."
	if len(leftOut) > 0 {
		body += "\nSome changes could not be saved and are not in this commit."
	}
	commit := []string{"-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "core.fsmonitor=false",
		"commit", "--quiet", "--no-verify", "--no-gpg-sign",
		"-m", agentrun.UnfinishedSubject,
		"-m", body}
	if cfg.GitName != "" && cfg.GitEmail != "" {
		g.env = append(g.env, "GIT_COMMITTER_NAME="+cfg.GitName, "GIT_COMMITTER_EMAIL="+cfg.GitEmail)
		// A flag, because a cherry-pick in progress would override the environment.
		commit = append(commit, "--author="+cfg.GitName+" <"+cfg.GitEmail+">")
	}
	if _, err := g.run(ctx, cfg.RepoDir, commit...); err != nil {
		return "", nil, err
	}
	sha, err = g.run(ctx, cfg.RepoDir, "rev-parse", "HEAD")
	if err == nil && sha == "" {
		err = errors.New("git gave no commit")
	}
	return sha, leftOut, err
}

// afterAdd reports whether g's index holds changes to commit, and what in the
// clone it doesn't hold. The exit code of git add can't say the latter: git also
// succeeds when it skips a directory it can't read, and when it adds only a
// pointer for a nested repository.
func afterAdd(ctx context.Context, g gitRunner, dir string) (staged bool, leftOut []string, err error) {
	var warnings bytes.Buffer
	g.warnings = &warnings
	out, err := g.run(ctx, dir, "-c", "core.fsmonitor=false", "status", "--porcelain=v2", "-z",
		"--untracked-files=normal", "--no-renames", "--ignore-submodules=none")
	if err != nil {
		return false, nil, err
	}
	for entry := range strings.SplitSeq(out, "\x00") {
		switch kind, rest, _ := strings.Cut(entry, " "); kind {
		case "", "#": // the end, or a header
		case "?":
			leftOut = append(leftOut, rest)
		case "1": // XY sub mH mI mW hH hI path
			f := strings.SplitN(rest, " ", 8)
			if len(f) != 8 || len(f[0]) != 2 {
				return false, nil, fmt.Errorf("git status gave %q", entry)
			}
			inIndex, inClone, mode, path := f[0][0] != '.', f[0][1] != '.', f[3], f[7]
			staged = staged || inIndex
			if inClone || inIndex && mode == "160000" { // a pointer to a nested repository
				leftOut = append(leftOut, path)
			}
		default:
			return false, nil, fmt.Errorf("git status gave %q", entry)
		}
	}
	// What git can't look into isn't listed, only warned of. gitEnv sets no
	// locale, so the text is in English.
	for line := range strings.Lines(warnings.String()) {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "could not open directory") || strings.HasSuffix(line, ": Permission denied") {
			leftOut = append(leftOut, line)
		}
	}
	return staged, leftOut, nil
}

// uncommitted reports whether the clone at dir holds changes that are not
// committed. Like saveUnfinished, it is for the claude step alone.
func uncommitted(ctx context.Context, dir string) (bool, error) {
	out, err := gitRunner{env: gitEnv("")}.run(ctx, dir, "-c", "core.fsmonitor=false", "--no-optional-locks", "status", "--porcelain", "--untracked-files=normal")
	return out != "", err
}
