package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

// saveTimeout bounds what the claude step does with a stopped run's changes,
// which must not use up the time finish needs.
const saveTimeout = 30 * time.Second

// saveUnfinished commits what a stopped run left uncommitted, on top of its own
// commits, and records in st the commit, or that the changes are lost. limit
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
		st.Saved, err = commitAll(ctx, cfg, limit)
	}
	if err != nil {
		// When even the check failed there may be nothing to lose, but saying
		// nothing could hide that there was.
		st.Uncommitted = true
		_, _ = fmt.Fprintf(log, "save the uncommitted changes: %v\n", err)
	}
}

// commitAll commits everything in the clone that isn't ignored and returns the
// commit. It uses an index of its own, so neither a lock left by a killed git
// command nor what the agent had staged matters. A merge the agent had begun is
// concluded with both its parents.
func commitAll(ctx context.Context, cfg Config, limit string) (string, error) {
	dir, err := os.MkdirTemp("", "save-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	g := gitRunner{env: append(gitEnv(""), "GIT_INDEX_FILE="+filepath.Join(dir, "index"))}
	commit := []string{"-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "core.fsmonitor=false",
		"commit", "--quiet", "--no-verify", "--no-gpg-sign",
		"-m", agentrun.UnfinishedSubject,
		"-m", "The run was stopped at " + limit + " before it committed these changes.\nNobody has checked them: the code may not build."}
	if cfg.GitName != "" && cfg.GitEmail != "" {
		g.env = append(g.env, "GIT_COMMITTER_NAME="+cfg.GitName, "GIT_COMMITTER_EMAIL="+cfg.GitEmail)
		// A flag, because a cherry-pick in progress would override the environment.
		commit = append(commit, "--author="+cfg.GitName+" <"+cfg.GitEmail+">")
	}
	for _, args := range [][]string{
		{"read-tree", "HEAD"},
		{"-c", "core.fsmonitor=false", "add", "-A"},
		commit,
	} {
		if _, err := g.run(ctx, cfg.RepoDir, args...); err != nil {
			return "", err
		}
	}
	sha, err := g.run(ctx, cfg.RepoDir, "rev-parse", "HEAD")
	if err == nil && sha == "" {
		err = errors.New("git gave no commit")
	}
	return sha, err
}

// uncommitted reports whether the clone at dir holds changes that are not
// committed. Like saveUnfinished, it is for the claude step alone.
func uncommitted(ctx context.Context, dir string) (bool, error) {
	out, err := gitRunner{env: gitEnv("")}.run(ctx, dir, "-c", "core.fsmonitor=false", "--no-optional-locks", "status", "--porcelain", "--untracked-files=normal")
	return out != "", err
}
