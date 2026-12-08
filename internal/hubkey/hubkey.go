// Package hubkey owns the hub's own age key. Every archive is also encrypted
// to the hub recipient so the hub can restore on its own.
package hubkey

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"filippo.io/age"

	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

var (
	// ErrAlreadyShown is returned once the private key has been revealed.
	ErrAlreadyShown = errors.New("hub private key was already shown")
	// ErrNotKept is returned when the hub does not hold the private key.
	ErrNotKept = errors.New("hub private key is not kept")
)

const (
	keyIdentity  = "hubkey.identity"
	keyRecipient = "hubkey.recipient"
	keyShown     = "hubkey.shown"
)

var (
	aad        = []byte("hubkey")
	valueFalse = []byte("false")
	valueTrue  = []byte("true")
)

// Key is the public half of the hub key.
type Key struct{ Recipient string }

// Ensure returns the hub key. An existing recipient is always returned as
// is, even after Forget: generating a new key would change the recipient of
// future archives and orphan the operator's copy. Otherwise a key is
// generated; if another process stored an identity first, that one is adopted.
func Ensure(ctx context.Context, st *store.Store, box *secretbox.Box) (Key, error) {
	recipient, found, err := st.Setting(ctx, keyRecipient)
	if err != nil {
		return Key{}, fmt.Errorf("load hub recipient: %w", err)
	}
	if !found {
		if recipient, err = createIdentity(ctx, st, box); err != nil {
			return Key{}, err
		}
		if _, err := st.CreateSetting(ctx, keyRecipient, recipient); err != nil {
			return Key{}, fmt.Errorf("save hub recipient: %w", err)
		}
	}
	if _, err := st.CreateSetting(ctx, keyShown, valueFalse); err != nil {
		return Key{}, fmt.Errorf("save hub key state: %w", err)
	}
	return Key{Recipient: string(recipient)}, nil
}

// createIdentity stores a fresh sealed identity unless one exists, and
// returns the recipient of whichever identity is stored.
func createIdentity(ctx context.Context, st *store.Store, box *secretbox.Box) ([]byte, error) {
	id, err := age.GenerateX25519Identity() //nolint:staticcheck // SA1019: X25519 is mandated by spec 6.3
	if err != nil {
		return nil, errors.New("generate hub key")
	}
	sealed, err := box.Seal([]byte(id.String()), aad)
	if err != nil {
		return nil, errors.New("seal hub identity")
	}
	created, err := st.CreateSetting(ctx, keyIdentity, sealed)
	if err != nil {
		return nil, fmt.Errorf("save hub identity: %w", err)
	}
	if created {
		return []byte(id.Recipient().String()), nil
	}
	// Lost the race: discard ours and adopt the stored identity.
	stored, err := load(ctx, st, box)
	if err != nil {
		return nil, err
	}
	return []byte(stored.Recipient().String()), nil
}

// Recipients returns the hub recipient plus extra, trimmed, de-duplicated and
// sorted. It fails before Ensure rather than return a list without the hub key.
func Recipients(ctx context.Context, st *store.Store, extra []string) ([]string, error) {
	hub, found, err := st.Setting(ctx, keyRecipient)
	if err != nil {
		return nil, fmt.Errorf("load hub recipient: %w", err)
	}
	if !found {
		return nil, errors.New("hub recipient is not initialised")
	}
	out := []string{string(hub)}
	for _, r := range extra {
		if r = strings.TrimSpace(r); r != "" {
			out = append(out, r)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// RevealOnce returns the private key the first time it is called and
// ErrAlreadyShown afterwards. The flip is atomic, so concurrent callers
// reveal at most once.
func RevealOnce(ctx context.Context, st *store.Store, box *secretbox.Box) (string, error) {
	id, err := load(ctx, st, box)
	if err != nil {
		return "", err
	}
	swapped, err := st.SwapSetting(ctx, keyShown, valueFalse, valueTrue)
	if err != nil {
		return "", fmt.Errorf("mark hub key shown: %w", err)
	}
	if !swapped {
		return "", ErrAlreadyShown
	}
	return id.String(), nil
}

// Identity returns the kept private key for hub-side restores.
func Identity(ctx context.Context, st *store.Store, box *secretbox.Box) (age.Identity, error) {
	return load(ctx, st, box)
}

// Forget deletes the stored private key (keep_private_key: false). It is
// idempotent; the recipient stays.
func Forget(ctx context.Context, st *store.Store) error {
	if err := st.DeleteSetting(ctx, keyIdentity); err != nil {
		return fmt.Errorf("forget hub identity: %w", err)
	}
	return nil
}

// load opens the stored identity. Errors never carry key material.
func load(ctx context.Context, st *store.Store, box *secretbox.Box) (*age.X25519Identity, error) {
	sealed, found, err := st.Setting(ctx, keyIdentity)
	if err != nil {
		return nil, fmt.Errorf("load hub identity: %w", err)
	}
	if !found {
		return nil, ErrNotKept
	}
	plain, err := box.Open(sealed, aad)
	if err != nil {
		return nil, errors.New("open hub identity: wrong HORTIX_SECRET_KEY or corrupted value")
	}
	id, err := age.ParseX25519Identity(string(plain))
	if err != nil {
		return nil, errors.New("parse hub identity: stored value is malformed")
	}
	return id, nil
}

// Shown reports whether RevealOnce has handed out the private key. Only then
// may keep_private_key: false forget it: the operator had their one chance
// to save it.
func Shown(ctx context.Context, st *store.Store) (bool, error) {
	v, _, err := st.Setting(ctx, keyShown)
	if err != nil {
		return false, fmt.Errorf("load hub key state: %w", err)
	}
	return string(v) == string(valueTrue), nil
}
