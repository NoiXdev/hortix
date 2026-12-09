package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/noixdev/hortix/internal/auth"
	"github.com/noixdev/hortix/internal/hubserver"
)

const userUsage = "usage: hortix user reset-totp <username>"

// cliActor is the audit actor of changes made with the command line on the
// hub host.
const cliActor = "cli"

// userCommand is `hortix user reset-totp <username>`: it opens the hub store
// directly and disables the user's TOTP, the recovery when no admin can sign
// in any more.
func userCommand(d Deps) Command {
	return Command{
		Summary: "manage hub users (user reset-totp <username>)",
		Run: func(ctx context.Context, args []string, out, errOut io.Writer) error {
			if len(args) == 0 || args[0] != "reset-totp" {
				return usagef("%s", userUsage)
			}
			fs := newFlagSet("user reset-totp", errOut, d.Getenv)
			pos, err := fs.parse(args[1:])
			if err != nil {
				return helpOrErr(err)
			}
			if len(pos) != 1 {
				return usagef("%s", userUsage)
			}
			return resetTOTP(ctx, d, pos[0], out)
		},
	}
}

func resetTOTP(ctx context.Context, d Deps, username string, out io.Writer) error {
	cfg, err := loadProcessConfig(d)
	if err != nil {
		return err
	}
	st, box, err := hubserver.OpenStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	s := &auth.Service{DB: st.DB(), Now: d.Now, Box: box}
	u, err := s.ResetTOTPByUsername(ctx, username)
	if errors.Is(err, auth.ErrUserNotFound) {
		return fmt.Errorf("user %s not found", username)
	}
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "TOTP disabled for %s\n", u.Username); err != nil {
		return err
	}
	// The reset stands even when its audit row cannot be written.
	if err := s.Audit(ctx, cliActor, "user.totp_reset", u.Username, nil); err != nil {
		return fmt.Errorf("TOTP was disabled, but %w", err)
	}
	return nil
}
