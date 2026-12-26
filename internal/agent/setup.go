package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strings"
)

// RunSetup runs the image's setup script with dir as its working directory.
// The step holds no token. A missing script is not an error, so images built
// before the step existed still work. A failure returns the script's stderr.
func RunSetup(ctx context.Context, script, dir string, stdout, stderr io.Writer) error {
	if _, err := os.Stat(script); errors.Is(err, fs.ErrNotExist) {
		_, _ = fmt.Fprintf(stderr, "orthanc-agent setup: no setup script at %s; nothing to do\n", script)
		return nil
	} else if err != nil {
		return err
	}
	var captured bytes.Buffer
	cmd := exec.CommandContext(ctx, "bash", script)
	cmd.Dir = dir
	cmd.Stdout = stdout
	cmd.Stderr = io.MultiWriter(stderr, &captured)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("setup script %s: %w: %s", script, err, strings.TrimSpace(captured.String()))
	}
	return nil
}
