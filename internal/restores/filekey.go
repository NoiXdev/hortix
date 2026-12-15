package restores

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"filippo.io/age"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/hubkey"
	"github.com/noixdev/hortix/internal/target"
)

var (
	// ErrWrongKey means the key (the uploaded one, else the hub key) does
	// not open the archive. It never carries the key.
	ErrWrongKey = errors.New("the key does not open this archive")
	// ErrTargetUnreadable means the archive's storage target could not be
	// read; the wrapped error says why.
	ErrTargetUnreadable = errors.New("the archive could not be read from its storage target")
)

// FileKey reads the age header of the archive at archiveKey on target
// targetID and unwraps its file key with ids, within the lister's timeout.
// Only the header is read; the hub never decrypts the archive itself.
func (l *Lister) FileKey(ctx context.Context, targetID, archiveKey string, ids ...age.Identity) ([]byte, error) {
	timeout := l.Timeout
	if timeout <= 0 {
		timeout = defaultListTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	spec, err := l.Catalog.TargetSpec(ctx, targetID)
	if err != nil {
		return nil, fmt.Errorf("load target %s: %w", targetID, err)
	}
	t, err := l.Targets(spec)
	if err != nil {
		return nil, fmt.Errorf("open target %s: %w", targetID, errors.Join(ErrTargetUnreadable, err))
	}
	rc, err := t.Get(ctx, archiveKey)
	if errors.Is(err, target.ErrNotFound) {
		return nil, &InvalidError{Field: "archive_key", Detail: "the archive is not on the target"}
	}
	if err != nil {
		return nil, fmt.Errorf("read archive %s: %w", archiveKey, errors.Join(ErrTargetUnreadable, err))
	}
	defer func() { _ = rc.Close() }()
	key, err := archive.FileKey(rc, ids...)
	switch {
	case errors.Is(err, archive.ErrKeyMismatch):
		return nil, ErrWrongKey
	case errors.Is(err, archive.ErrNotAnArchive):
		return nil, &InvalidError{Field: "archive_key", Detail: "the object is not a readable archive"}
	case err != nil:
		return nil, fmt.Errorf("read archive %s: %w", archiveKey, errors.Join(ErrTargetUnreadable, err))
	}
	return key, nil
}

// fileKey returns the file key of the archive at archiveKey on targetID,
// unwrapped with the uploaded key, else the hub key, else ErrKeyRequired.
// The agent gets this key, which opens that archive only, never an
// identity: an identity would open every archive sealed to it.
func (o *Orchestrator) fileKey(ctx context.Context, targetID, archiveKey, key string) ([]byte, error) {
	ids, err := o.identities(ctx, key)
	if err != nil {
		return nil, err
	}
	return o.Lister.FileKey(ctx, targetID, archiveKey, ids...)
}

// identities returns the uploaded key's identities, else the hub key,
// else ErrKeyRequired.
func (o *Orchestrator) identities(ctx context.Context, key string) ([]age.Identity, error) {
	if strings.TrimSpace(key) != "" {
		k, err := uploadedKey(key)
		if err != nil {
			return nil, err
		}
		ids, err := age.ParseIdentities(strings.NewReader(string(k)))
		if err != nil {
			return nil, ErrBadKey
		}
		return ids, nil
	}
	id, err := o.HubKey(ctx)
	if errors.Is(err, hubkey.ErrNotKept) {
		return nil, ErrKeyRequired
	}
	if err != nil {
		// hubkey's errors never carry key material.
		return nil, fmt.Errorf("load the hub key: %w", err)
	}
	return []age.Identity{id}, nil
}
