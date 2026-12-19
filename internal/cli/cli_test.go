package cli_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/cli"
	"github.com/petebeegle-lab/orthanc/internal/version"
)

func TestVersionPrintsTheBuildVersion(t *testing.T) {
	var out, errOut bytes.Buffer

	code := cli.Run(context.Background(), []string{"version"}, noEnv, &out, &errOut)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr: %q)", code, errOut.String())
	}
	if got, want := strings.TrimSpace(out.String()), version.Version; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
}

func TestUnknownCommandPrintsUsageAndExits2(t *testing.T) {
	var out, errOut bytes.Buffer

	code := cli.Run(context.Background(), []string{"frobnicate"}, noEnv, &out, &errOut)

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

	code := cli.Run(context.Background(), nil, noEnv, &out, &errOut)

	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "Usage:") {
		t.Errorf("stderr = %q, want usage", errOut.String())
	}
}

func TestHelpPrintsUsageToStdout(t *testing.T) {
	var out, errOut bytes.Buffer

	code := cli.Run(context.Background(), []string{"help"}, noEnv, &out, &errOut)

	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "Usage:") {
		t.Errorf("stdout = %q, want usage", out.String())
	}
}

func noEnv(string) string { return "" }

func env(kv map[string]string) func(string) string {
	return func(k string) string { return kv[k] }
}

func TestSubcommandUsageErrors(t *testing.T) {
	cases := map[string]struct {
		args    []string
		env     map[string]string
		code    int
		wantErr string
	}{
		"run needs a config":         {[]string{"run"}, nil, 2, "--config"},
		"run with a missing config":  {[]string{"run", "--config", "/nonexistent/orthanc.json"}, nil, 1, "/nonexistent/orthanc.json"},
		"setup needs a repo":         {[]string{"setup"}, nil, 2, "--repo"},
		"setup repo needs an owner":  {[]string{"setup", "--repo", "orthanc"}, nil, 2, "owner/name"},
		"setup needs credentials":    {[]string{"setup", "--repo", "petebeegle-lab/orthanc"}, nil, 1, "GITHUB_TOKEN"},
		"setup needs the key path":   {[]string{"setup", "--repo", "petebeegle-lab/orthanc"}, map[string]string{"ORTHANC_APP_ID": "1"}, 1, "ORTHANC_PRIVATE_KEY_PATH"},
		"setup rejects a bad app id": {[]string{"setup", "--repo", "petebeegle-lab/orthanc"}, map[string]string{"ORTHANC_APP_ID": "abc", "ORTHANC_PRIVATE_KEY_PATH": "/k"}, 1, "ORTHANC_APP_ID"},
		"unknown flag":               {[]string{"setup", "--nope"}, nil, 2, "-nope"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := cli.Run(context.Background(), tc.args, env(tc.env), &out, &errOut)
			if code != tc.code {
				t.Errorf("exit code = %d, want %d (stderr: %s)", code, tc.code, errOut.String())
			}
			if !strings.Contains(errOut.String(), tc.wantErr) {
				t.Errorf("stderr = %q, want it to mention %q", errOut.String(), tc.wantErr)
			}
		})
	}
}

func TestUsageListsEveryCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	cli.Run(context.Background(), []string{"help"}, noEnv, &out, &errOut)
	for _, cmd := range []string{"run", "setup", "version", "help"} {
		if !strings.Contains(out.String(), "  "+cmd+" ") {
			t.Errorf("usage does not list %q:\n%s", cmd, out.String())
		}
	}
}
