package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/noixdev/hortix/internal/buildinfo"
)

func versionCommand() Command {
	return Command{
		Summary: "print the hortix version",
		Run: func(_ context.Context, _ []string, out, _ io.Writer) error {
			_, err := fmt.Fprintf(out, "hortix %s\n", buildinfo.Version)
			return err
		},
	}
}
