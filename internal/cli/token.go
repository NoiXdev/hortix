package cli

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/ca"
	"github.com/noixdev/hortix/internal/enroll"
	"github.com/noixdev/hortix/internal/hubserver"
)

const (
	createUsage = "usage: hortix token create [--max-uses N] [--ttl 24h] | list | revoke <id>"
	revokeUsage = "usage: hortix token revoke <id>"
)

// tokenCommand is `hortix token create|list|revoke`: it opens the hub
// store directly. create makes sure the CA exists and prints a new
// enrollment token on stdout; list prints the tokens without secrets;
// revoke ends a token for every later enrollment.
func tokenCommand(d Deps) Command {
	return Command{
		Summary: "manage agent enrollment tokens (token create, list, revoke)",
		Run: func(ctx context.Context, args []string, out, errOut io.Writer) error {
			if len(args) > 0 && args[0] == "list" {
				if len(args) > 1 {
					return usagef("unexpected argument %q", args[1])
				}
				return listTokens(ctx, d, out)
			}
			if len(args) > 0 && args[0] == "revoke" {
				if len(args) != 2 {
					return usagef("%s", revokeUsage)
				}
				id, err := uuid.Parse(args[1])
				if err != nil {
					return usagef("%q is not a token id", args[1])
				}
				return revokeToken(ctx, d, id, errOut)
			}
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

// withEnroll opens the hub store and runs fn on its enrollment service.
func withEnroll(ctx context.Context, d Deps, fn func(*enroll.Service) error) error {
	cfg, err := loadProcessConfig(d)
	if err != nil {
		return err
	}
	st, _, err := hubserver.OpenStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	return fn(enroll.New(st.DB(), d.Now))
}

// listTokens prints one line per token: id, uses, state, expiry, creator.
func listTokens(ctx context.Context, d Deps, out io.Writer) error {
	return withEnroll(ctx, d, func(s *enroll.Service) error {
		infos, err := s.ListTokens(ctx)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "ID\tUSES\tSTATE\tEXPIRES\tCREATED BY")
		now := d.Now()
		for _, ti := range infos {
			state := "active"
			switch {
			case ti.RevokedAt != nil:
				state = "revoked"
			case !ti.ExpiresAt.After(now):
				state = "expired"
			case ti.Uses >= ti.MaxUses:
				state = "used up"
			}
			_, _ = fmt.Fprintf(tw, "%s\t%d/%d\t%s\t%s\t%s\n", ti.ID, ti.Uses, ti.MaxUses, state,
				ti.ExpiresAt.Format(time.RFC3339), ti.CreatedBy)
		}
		return tw.Flush()
	})
}

// revokeToken revokes token id.
func revokeToken(ctx context.Context, d Deps, id uuid.UUID, errOut io.Writer) error {
	return withEnroll(ctx, d, func(s *enroll.Service) error {
		if err := s.RevokeToken(ctx, id); err != nil {
			return fmt.Errorf("revoke token %s: %w", id, err)
		}
		_, err := fmt.Fprintf(errOut, "revoked token %s\n", id)
		return err
	})
}
