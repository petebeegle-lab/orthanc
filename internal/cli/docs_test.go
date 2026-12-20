package cli_test

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/cli"
	"github.com/petebeegle-lab/orthanc/internal/docscheck"
)

const cliPage = "../../docs/cli.md"

func output(t *testing.T, args ...string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := cli.Run(context.Background(), args, noEnv, &out, &errOut); code != 0 {
		t.Fatalf("orthanc %v: exit %d: %s", args, code, errOut.String())
	}
	return out.String() + errOut.String()
}

// commands reads the command names from the help text.
func commands(t *testing.T) []string {
	t.Helper()
	var out []string
	in := false
	for _, line := range strings.Split(output(t, "help"), "\n") {
		switch {
		case line == "Commands:":
			in = true
		case in && strings.HasPrefix(line, "  "):
			out = append(out, strings.Fields(line)[0])
		default:
			in = false
		}
	}
	if len(out) == 0 {
		t.Fatal("no commands found in the help text")
	}
	return out
}

var flagLine = regexp.MustCompile(`(?m)^\s+-(\S+)`)

// flags runs each command with -h and reads its flag names, written as the
// docs write them, with two dashes.
func flags(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, c := range commands(t) {
		if c == "help" || c == "version" {
			continue
		}
		for _, m := range flagLine.FindAllStringSubmatch(output(t, c, "-h"), -1) {
			out = append(out, "--"+m[1])
		}
	}
	if len(out) == 0 {
		t.Fatal("no flags found")
	}
	return out
}

var envVar = regexp.MustCompile(`\b[A-Z][A-Z0-9]*_[A-Z0-9_]+\b`)

func envVars(t *testing.T) []string {
	t.Helper()
	seen := map[string]bool{}
	var out []string
	for _, v := range envVar.FindAllString(output(t, "help"), -1) {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		t.Fatal("no environment variables found in the help text")
	}
	return out
}

func TestEveryCommandFlagAndVariableIsDocumented(t *testing.T) {
	docscheck.Missing(t, cliPage, commands(t))
	docscheck.Missing(t, cliPage, flags(t))
	docscheck.Missing(t, cliPage, envVars(t))
}

func TestCLICheckReportsAnUndocumentedFlag(t *testing.T) {
	got := docscheck.FindMissing(cliPage, append(flags(t), "--nonesuch"))
	if len(got) != 1 || got[0] != "--nonesuch" {
		t.Errorf("missing = %v, want only --nonesuch", got)
	}
}

func TestFlagsIncludeEachCommandsOwn(t *testing.T) {
	have := strings.Join(flags(t), " ")
	for _, want := range []string{"--config", "--log-level", "--repo", "--project"} {
		if !strings.Contains(have, want) {
			t.Errorf("flags lack %s: %s", want, have)
		}
	}
}
