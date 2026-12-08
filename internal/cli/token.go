package cli

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/noixdev/hortix/internal/ca"
	"github.com/noixdev/hortix/internal/enroll"
	"github.com/noixdev/hortix/internal/hubserver"
)

const createUsage = "usage: hortix token create [--max-uses N] [--ttl 24h]"

// tokenCommand is `hortix token create`: it opens the hub store directly,
// makes sure the CA exists and prints a new enrollment token on stdout.
func tokenCommand(d Deps) Command {
	return Command{
		Summary: "manage agent enrollment tokens (token create)",
		Run: func(ctx context.Context, args []string, out, errOut io.Writer) error {
			if len(args) == 0 || args[0] != "create" {
				return usagef("%s", createUsage)
			}
			fs := newFlagSet("token create", errOut, d.Getenv)
			maxUses := fs.Int("max-uses", 1, "how many agents may enroll with the token")
			ttl := fs.Duration("ttl", 24*time.Hour, "how long the token stays valid")
			fs.noEnv("max-uses", "ttl")
			if err := fs.parseNoArgs(args[1:]); err != nil {
				return helpOrErr(err)
			}
			if *maxUses < 1 {
				return usagef("--max-uses must be at least 1")
			}
			if *ttl <= 0 {
				return usagef("--ttl must be positive")
			}
			return createToken(ctx, d, *maxUses, *ttl, out, errOut)
		},
	}
}

func createToken(ctx context.Context, d Deps, maxUses int, ttl time.Duration, out, errOut io.Writer) error {
	cfg, err := loadProcessConfig(d)
	if err != nil {
		return err
	}
	st, box, err := hubserver.OpenStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	authority := ca.New(st, box, d.Now)
	if err := authority.Ensure(ctx); err != nil {
		return fmt.Errorf("ensure CA: %w", err)
	}
	tok, err := enroll.New(st.DB(), d.Now).CreateToken(ctx, maxUses, ttl, "cli")
	if err != nil {
		return fmt.Errorf("create token: %w", err)
	}
	tok.CAPin = authority.Pin()
	if _, err := fmt.Fprintln(out, enroll.Format(tok)); err != nil {
		return err
	}
	_, err = fmt.Fprintf(errOut, "expires %s, max uses %d\n", d.Now().Add(ttl).UTC().Format(time.RFC3339), maxUses)
	return err
}
