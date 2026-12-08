// Command hortix is the Hortix backup tool.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/noixdev/hortix/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	code := cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
