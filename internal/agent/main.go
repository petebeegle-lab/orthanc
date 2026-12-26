package agent

import (
	"context"
	"fmt"
	"io"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

// Main runs one step of the agent Job and returns the exit code.
func Main(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		_, _ = fmt.Fprintln(stderr, "usage: orthanc-agent prepare|setup|claude|finish")
		return 2
	}
	step := args[0]
	switch step {
	case "prepare", "setup", "claude", "finish":
	default:
		_, _ = fmt.Fprintf(stderr, "orthanc-agent: unknown step %q; want prepare, setup, claude or finish\n", step)
		return 2
	}
	cfg, err := ConfigFromEnv(getenv)
	if err != nil {
		if step == "finish" {
			// The controller reads finish's outcome line; always give it one.
			_, _ = fmt.Fprintln(stdout, agentrun.Outcome{Error: err.Error()}.Line())
		}
		_, _ = fmt.Fprintf(stderr, "orthanc-agent %s: %v\n", step, err)
		return 1
	}
	switch step {
	case "prepare":
		err = Prepare(ctx, cfg, stderr)
	case "setup":
		err = RunSetup(ctx, agentrun.SetupScript, agentrun.RepoDir, stdout, stderr)
	case "claude":
		err = RunClaude(ctx, cfg, agentrun.PromptFile, getenv(agentrun.EnvModel), getenv(agentrun.EnvEffort), stdout, stderr)
	case "finish":
		err = Finish(ctx, cfg, stdout)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "orthanc-agent %s: %v\n", step, err)
		return 1
	}
	return 0
}
