package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/noixdev/hortix/internal/api"
	"github.com/noixdev/hortix/internal/buildinfo"
)

// openapiCommand prints the hub's OpenAPI document; web/scripts/api-gen.sh
// generates the SPA's API types from it.
func openapiCommand() Command {
	return Command{
		Summary: "print the hub's OpenAPI document as JSON",
		Run: func(_ context.Context, args []string, out, _ io.Writer) error {
			if len(args) > 0 {
				return usagef("openapi takes no arguments")
			}
			doc, err := api.OpenAPIJSON(buildinfo.Version)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(out, "%s\n", doc); err != nil {
				return fmt.Errorf("write openapi document: %w", err)
			}
			return nil
		},
	}
}
