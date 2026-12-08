package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"filippo.io/age"
)

func keygenCommand(d Deps) Command {
	return Command{
		Summary: "generate an age identity and print its recipient",
		Run: func(_ context.Context, args []string, out, errOut io.Writer) error {
			fs := newFlagSet("keygen", errOut, d.Getenv)
			path := fs.String("out", "", "file to write the identity to (mode 0600, must not exist)")
			if err := fs.parseNoArgs(args); err != nil {
				return helpOrErr(err)
			}
			if *path == "" {
				return usagef("--out is required")
			}
			id, err := age.GenerateHybridIdentity()
			if err != nil {
				return fmt.Errorf("generate identity: %w", err)
			}
			f, err := os.OpenFile(*path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // user-supplied path
			if err != nil {
				if errors.Is(err, os.ErrExist) {
					return usagef("%s already exists; refusing to overwrite it", *path)
				}
				return fmt.Errorf("create identity file: %w", err)
			}
			_, werr := fmt.Fprintf(f, "# public key: %s\n%s\n", id.Recipient(), id)
			if cerr := f.Close(); werr == nil {
				werr = cerr
			}
			if werr != nil {
				_ = os.Remove(*path)
				return fmt.Errorf("write identity file: %w", werr)
			}
			_, err = fmt.Fprintln(out, id.Recipient())
			return err
		},
	}
}
