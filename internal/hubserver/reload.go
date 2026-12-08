package hubserver

import (
	"context"
	"errors"

	"github.com/noixdev/hortix/internal/auth"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/config"
)

// errReloadFailed is what a caller of reload sees for a failure that is not
// in the config file; the cause, which may name internals, is only logged.
var errReloadFailed = errors.New("reload failed: see hub log")

// watchSignals reloads the config file on every signal until ctx ends.
func (h *hubProc) watchSignals(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-h.d.Signals:
			if !ok {
				return
			}
			if _, err := h.reload(ctx); err != nil {
				h.log.ErrorContext(ctx, "config reload failed", "error", err)
			}
		}
	}
}

// reload re-reads the config file, applies it (catalog and users), makes it
// current and pushes the changed policies. It backs both SIGHUP and the
// API's POST /config/reload, one at a time.
//
// The error is shown to API callers: a config error (load, validation)
// comes back verbatim, as it never holds a secret; any other failure is
// logged and returned as errReloadFailed. The warnings are those of the
// catalog reconcile.
//
// What an error leaves behind depends on the step that failed:
//   - load or validation, or the catalog reconcile (one transaction): nothing
//     changed, the previous config stays current;
//   - the user reconcile, which runs after the catalog committed: the
//     catalog holds the new file's targets, policies and credentials, while
//     the users and the current config (hub settings) are the previous ones;
//   - keep_private_key or the policy push: the new config is already
//     current and applied; only that step failed (agents still get their
//     policy on the next push or reconnect).
func (h *hubProc) reload(ctx context.Context) ([]string, error) {
	h.reloadMu.Lock()
	defer h.reloadMu.Unlock()

	f, err := config.LoadEnv(h.d.Getenv, h.d.ReadFile)
	if err != nil {
		return nil, err
	}
	warnings, err := h.apply(ctx, f)
	if err != nil {
		if isConfigError(err) {
			return nil, err
		}
		h.log.ErrorContext(ctx, "apply reloaded config", "error", err)
		return nil, errReloadFailed
	}
	h.cfg.Store(&f)
	if err := h.keys.applyPolicy(ctx); err != nil {
		h.log.ErrorContext(ctx, "apply keep_private_key after reload", "error", err)
		return nil, errReloadFailed
	}
	if err := h.pusher.PushAll(ctx); err != nil {
		h.log.ErrorContext(ctx, "push policies after reload", "error", err)
		return nil, errReloadFailed
	}
	h.log.InfoContext(ctx, "config reloaded", "path", f.Path, "warnings", len(warnings))
	return warnings, nil
}

// isConfigError reports whether err is a validation error of the file.
func isConfigError(err error) bool {
	for _, target := range []error{
		catalog.ErrInvalid, auth.ErrInvalidUsername, auth.ErrInvalidRole, auth.ErrPasswordTooShort, auth.ErrUserExists,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}
