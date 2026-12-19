package cli_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/cli"
	"github.com/petebeegle-lab/orthanc/internal/version"
)

func TestVersionPrintsTheBuildVersion(t *testing.T) {
	var out, errOut bytes.Buffer

	code := cli.Run([]string{"version"}, &out, &errOut)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr: %q)", code, errOut.String())
	}
	if got, want := strings.TrimSpace(out.String()), version.Version; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
}

func TestUnknownCommandPrintsUsageAndExits2(t *testing.T) {
	var out, errOut bytes.Buffer

	code := cli.Run([]string{"frobnicate"}, &out, &errOut)

	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), `unknown command "frobnicate"`) {
		t.Errorf("stderr = %q, want it to name the unknown command", errOut.String())
	}
	if !strings.Contains(errOut.String(), "Usage:") {
		t.Errorf("stderr = %q, want usage", errOut.String())
	}
}

func TestNoCommandPrintsUsageAndExits2(t *testing.T) {
	var out, errOut bytes.Buffer

	code := cli.Run(nil, &out, &errOut)

	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "Usage:") {
		t.Errorf("stderr = %q, want usage", errOut.String())
	}
}

func TestHelpPrintsUsageToStdout(t *testing.T) {
	var out, errOut bytes.Buffer

	code := cli.Run([]string{"help"}, &out, &errOut)

	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "Usage:") {
		t.Errorf("stdout = %q, want usage", out.String())
	}
}
