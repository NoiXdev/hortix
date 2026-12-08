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
			pq := fs.Bool("post-quantum", false, "generate a post-quantum hybrid identity (age1pq… recipient) instead of X25519")
			if err := fs.parseNoArgs(args); err != nil {
				return helpOrErr(err)
			}
			if *path == "" {
				return usagef("--out is required")
			}
			id, err := generateIdentity(*pq)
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
			_, werr := fmt.Fprintf(f, "# public key: %s\n%s\n", id.recipient(), id)
			if cerr := f.Close(); werr == nil {
				werr = cerr
			}
			if werr != nil {
				_ = os.Remove(*path)
				return fmt.Errorf("write identity file: %w", werr)
			}
			_, err = fmt.Fprintln(out, id.recipient())
			return err
		},
	}
}

// identity is a generated age identity: X25519 (spec §6.3, the default) or
// post-quantum hybrid.
type identity interface {
	fmt.Stringer
	recipient() age.Recipient
}

type x25519Identity struct{ *age.X25519Identity }

func (i x25519Identity) recipient() age.Recipient { return i.Recipient() }

type hybridIdentity struct{ *age.HybridIdentity }

func (i hybridIdentity) recipient() age.Recipient { return i.Recipient() }

func generateIdentity(postQuantum bool) (identity, error) {
	if postQuantum {
		id, err := age.GenerateHybridIdentity()
		if err != nil {
			return nil, err
		}
		return hybridIdentity{id}, nil
	}
	id, err := age.GenerateX25519Identity() //nolint:staticcheck // X25519 is the spec's default; --post-quantum opts in to hybrid keys
	if err != nil {
		return nil, err
	}
	return x25519Identity{id}, nil
}
