// Command orthanc-agent runs the steps of an agent Job: prepare, claude and
// finish. See package agent.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/petebeegle-lab/orthanc/internal/agent"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := agent.Main(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
