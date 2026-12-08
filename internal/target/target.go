// Package target abstracts the remote store archives are uploaded to.
package target

import (
	"context"
	"errors"
	"io"
	"time"
)

// ErrNotFound is returned (wrapped) by Get when the key does not exist.
var ErrNotFound = errors.New("object not found")

// ObjectInfo describes a stored object; Key is relative to the target prefix.
type ObjectInfo struct {
	Key     string
	Size    int64
	ModTime time.Time
}

// Target is a remote archive store. All keys are relative to the target's
// configured prefix.
type Target interface {
	Name() string
	// Put uploads r under key; size -1 means unknown (streamed).
	Put(ctx context.Context, key string, r io.Reader, size int64) error
	// List returns all objects below the directory prefix, recursive, sorted by
	// key. A non-empty prefix not ending in "/" gets "/" appended, so
	// "a1/shop" does not match "a1/shopping/...".
	List(ctx context.Context, prefix string) ([]ObjectInfo, error)
	// Get opens key; a missing key satisfies errors.Is(err, ErrNotFound).
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	// Delete removes key; deleting a missing key is not an error.
	Delete(ctx context.Context, key string) error
}

// ArchiveKey returns "<agent-id>/<job>/<name>".
func ArchiveKey(agentID, job, name string) string {
	return agentID + "/" + job + "/" + name
}

// PreRestoreKey returns "<agent-id>/<job>/pre-restore/<name>".
func PreRestoreKey(agentID, job, name string) string {
	return agentID + "/" + job + "/pre-restore/" + name
}
