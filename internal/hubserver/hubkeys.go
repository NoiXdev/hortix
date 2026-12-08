package hubserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/hubkey"
	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

// hubKeys is the hub's own age key as the API and the policy pusher use it
// (api.HubKeyAPI). It reads the current config, so a reload changes the
// extra recipients and keep_private_key.
type hubKeys struct {
	st  *store.Store
	box *secretbox.Box
	cfg func() *config.File
	log *slog.Logger
}

// Recipients returns the hub recipient plus encryption.recipients.
func (k *hubKeys) Recipients(ctx context.Context) ([]string, error) {
	return hubkey.Recipients(ctx, k.st, k.cfg().Encryption.Recipients)
}

// RevealOnce returns the private key once; with keep_private_key: false the
// hub forgets it right after it was shown.
func (k *hubKeys) RevealOnce(ctx context.Context) (string, error) {
	id, err := hubkey.RevealOnce(ctx, k.st, k.box)
	if err != nil {
		return "", err
	}
	if err := k.applyPolicy(ctx); err != nil {
		// The key was revealed: the caller must still get it. The next
		// start or reload forgets it.
		k.log.ErrorContext(ctx, "forget hub private key", "error", err)
	}
	return id, nil
}

// applyPolicy forgets the stored private key when keep_private_key is false
// and the key has been revealed. A key that was never shown is kept: the
// operator would lose their only chance to save it.
func (k *hubKeys) applyPolicy(ctx context.Context) error {
	if keep := k.cfg().Encryption.KeepPrivateKey; keep == nil || *keep {
		return nil
	}
	shown, err := hubkey.Shown(ctx, k.st)
	if err != nil {
		return err
	}
	if !shown {
		return nil
	}
	if _, err := hubkey.Identity(ctx, k.st, k.box); errors.Is(err, hubkey.ErrNotKept) {
		return nil // already forgotten
	}
	if err := hubkey.Forget(ctx, k.st); err != nil {
		return fmt.Errorf("forget hub private key: %w", err)
	}
	k.log.InfoContext(ctx, "hub private key forgotten (keep_private_key: false); hub-side restores need the operator's copy")
	return nil
}
