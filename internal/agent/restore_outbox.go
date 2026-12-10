package agent

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
)

const restoreOutboxDir = "restore-outbox"

// RestoreOutbox buffers restore results on disk until the hub acknowledges
// them, like the Outbox does for run results: a restore that ends while the
// hub is unreachable is reported after the agent reconnects, and a RestoreRun
// delivered again after the restore ended is answered from here. Each result
// is one file <Dir>/agent/restore-outbox/<restore_id>.pb (0600), written
// atomically. Log receives quarantined files; nil discards.
type RestoreOutbox struct {
	Dir string
	Log *slog.Logger
}

func (o *RestoreOutbox) dir() string { return filepath.Join(o.Dir, identityDir, restoreOutboxDir) }

func (o *RestoreOutbox) log() *slog.Logger {
	if o.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return o.Log
}

// checkRestoreID accepts only the canonical lowercase UUID form, so a
// restore id can never name a path outside the outbox.
func checkRestoreID(id string) error { return checkUUID("restore", id) }

// Put stores r atomically, replacing an earlier copy of the same restore.
func (o *RestoreOutbox) Put(r *agentpb.RestoreResult) error {
	if err := checkRestoreID(r.GetRestoreId()); err != nil {
		return fmt.Errorf("put restore result: %w", err)
	}
	raw, err := proto.Marshal(r)
	if err != nil {
		return fmt.Errorf("marshal restore result: %w", err)
	}
	if err := writeFileAtomic(o.dir(), r.GetRestoreId()+outboxExt, raw, 0o600); err != nil {
		return fmt.Errorf("write restore result: %w", err)
	}
	return nil
}

// Pending returns the stored results ordered by started_at, then
// restore_id. A file that does not decode is renamed to <name>.corrupt,
// logged and skipped.
func (o *RestoreOutbox) Pending() ([]*agentpb.RestoreResult, error) {
	out, err := readBuffered(o.dir(), o.log(), func() *agentpb.RestoreResult { return &agentpb.RestoreResult{} })
	if err != nil {
		return nil, fmt.Errorf("read restore results: %w", err)
	}
	slices.SortFunc(out, func(a, b *agentpb.RestoreResult) int {
		return cmp.Or(
			a.GetStartedAt().AsTime().Compare(b.GetStartedAt().AsTime()),
			cmp.Compare(a.GetRestoreId(), b.GetRestoreId()),
		)
	})
	return out, nil
}

// Get returns the stored result of id; ok is false when there is none. A
// file that cannot be read is renamed to <name>.corrupt, as Pending does,
// and reported as an error.
func (o *RestoreOutbox) Get(id string) (*agentpb.RestoreResult, bool, error) {
	if err := checkRestoreID(id); err != nil {
		return nil, false, fmt.Errorf("get restore result: %w", err)
	}
	name := id + outboxExt
	r := &agentpb.RestoreResult{}
	err := readMessage(filepath.Join(o.dir(), name), r)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		quarantine(o.log(), o.dir(), name, err)
		return nil, false, fmt.Errorf("get restore result: %w", err)
	}
	return r, true, nil
}

// Ack removes the result of id. Acknowledging an unknown restore is a
// no-op.
func (o *RestoreOutbox) Ack(id string) error {
	if err := checkRestoreID(id); err != nil {
		return fmt.Errorf("ack restore result: %w", err)
	}
	if err := os.Remove(filepath.Join(o.dir(), id+outboxExt)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove restore result: %w", err)
	}
	return nil
}
