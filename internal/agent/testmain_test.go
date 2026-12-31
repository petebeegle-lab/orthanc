package agent_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// seededRemote is a bare repository with one commit on main. newWorld copies it.
var seededRemote string

// TestMain sets up what the tests share, so that they can run in parallel: a
// `claude` on PATH and the seeded remote. The tests of the shipped setup script
// call t.Setenv, so they can't be parallel. Go finishes those before it resumes
// the parallel ones, which therefore never see their environment.
func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	root, err := os.MkdirTemp("", "agent-test-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = os.RemoveAll(root) }()
	if err := shareClaude(filepath.Join(root, "bin")); err != nil {
		fmt.Fprintln(os.Stderr, "put claude on PATH:", err)
		return 1
	}
	seededRemote = filepath.Join(root, "remote.git")
	if err := seedRemote(seededRemote, filepath.Join(root, "seed")); err != nil {
		fmt.Fprintln(os.Stderr, "seed the remote:", err)
		return 1
	}
	return m.Run()
}

// shareClaude puts a `claude` on PATH that runs the script claudeScript wrote for
// the test. RunClaude starts it in the clone, so .. is the test's own workspace.
//
// Only sh reads that script. Executing a file just written can fail with "text
// file busy" while other tests start processes.
func shareClaude(dir string) error {
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\nexec sh ../claude.sh\n"), 0o755); err != nil {
		return err
	}
	return os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// seedRemote makes the bare repository remote, with seed as a scratch repository. It
// fetches the commit with maintenance off, because a push can leave git tidying
// the repository in the background while tests copy it.
func seedRemote(remote, seed string) error {
	if err := os.Mkdir(seed, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("hello\n"), 0o644); err != nil {
		return err
	}
	for _, cmd := range []*exec.Cmd{
		gitCommand(seed, "init", "-b", "main"),
		gitCommand(seed, "add", "."),
		gitCommand(seed, "commit", "-m", "seed"),
		gitCommand(seed, "init", "--bare", "--template=", "-b", "main", remote), // without the sample hooks
		gitCommand(seed, "-C", remote, "-c", "gc.auto=0", "-c", "maintenance.auto=false", "fetch", seed, "HEAD:refs/heads/main"),
	} {
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("%v: %w\n%s", cmd.Args, err, out)
		}
	}
	return nil
}
