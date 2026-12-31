package agent_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agent"
)

func TestRunSetupSkipsAMissingScript(t *testing.T) {
	t.Parallel()
	var out, errOut bytes.Buffer
	if err := agent.RunSetup(t.Context(), filepath.Join(t.TempDir(), "nope.sh"), t.TempDir(), &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut.String(), "no setup script") {
		t.Errorf("stderr = %q, want a note that nothing ran", errOut.String())
	}
}

func TestRunSetupRunsTheScriptInTheRepo(t *testing.T) {
	t.Parallel()
	dir, repo := t.TempDir(), t.TempDir()
	script := filepath.Join(dir, "setup.sh")
	if err := os.WriteFile(script, []byte("pwd > ran\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if err := agent.RunSetup(t.Context(), script, repo, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(repo, "ran"))
	if err != nil {
		t.Fatal("the script did not run in the repo dir:", err)
	}
	if want, _ := filepath.EvalSymlinks(repo); strings.TrimSpace(string(got)) != want {
		t.Errorf("cwd = %q, want %q", got, want)
	}
}

func TestRunSetupReportsAFailureWithItsStderr(t *testing.T) {
	t.Parallel()
	script := filepath.Join(t.TempDir(), "setup.sh")
	if err := os.WriteFile(script, []byte("echo boom >&2\nexit 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	err := agent.RunSetup(t.Context(), script, t.TempDir(), &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("err = %v, want it to include the script's stderr", err)
	}
}
