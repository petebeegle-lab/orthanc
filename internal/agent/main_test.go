package agent_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agent"
)

func TestMainRejectsUnknownSteps(t *testing.T) {
	t.Parallel()
	var out, errOut bytes.Buffer
	if code := agent.Main(t.Context(), []string{"dance"}, func(string) string { return "" }, &out, &errOut); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "prepare, setup, claude or finish") {
		t.Errorf("stderr = %q", errOut.String())
	}
}

func TestMainNeedsTheRunEnvironment(t *testing.T) {
	t.Parallel()
	var out, errOut bytes.Buffer
	if code := agent.Main(t.Context(), []string{"prepare"}, func(string) string { return "" }, &out, &errOut); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "ORTHANC_REMOTE") {
		t.Errorf("stderr = %q, want the missing variable named", errOut.String())
	}
}

func TestFinishPrintsAnOutcomeEvenWhenTheEnvironmentIsBroken(t *testing.T) {
	t.Parallel()
	var out, errOut bytes.Buffer
	agent.Main(t.Context(), []string{"finish"}, func(string) string { return "" }, &out, &errOut)
	if !strings.Contains(out.String(), "ORTHANC-OUTCOME ") {
		t.Errorf("stdout = %q, want an outcome line for the controller", out.String())
	}
}
