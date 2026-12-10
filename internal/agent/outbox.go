package agent

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
)

const (
	outboxDir     = "outbox"
	outboxExt     = ".pb"
	corruptSuffix = ".corrupt"
)

// Outbox buffers run results on disk until the hub acknowledges them, so a
// result produced while the hub is unreachable is delivered after the agent
// reconnects. Each result is one file <Dir>/agent/outbox/<run_id>.pb (0600).
// Log receives quarantined files; nil discards.
type Outbox struct {
	Dir string
	Log *slog.Logger
}

func (o *Outbox) dir() string { return filepath.Join(o.Dir, identityDir, outboxDir) }

func (o *Outbox) log() *slog.Logger {
	if o.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return o.Log
}

// checkRunID accepts only the canonical lowercase UUID form, so a run id
// can never name a path outside the outbox.
func checkRunID(id string) error { return checkUUID("run", id) }

// checkUUID accepts only the canonical lowercase UUID form of a kind id.
func checkUUID(kind, id string) error {
	u, err := uuid.Parse(id)
	if err != nil || u.String() != id {
		return fmt.Errorf("invalid %s id %q", kind, id)
	}
	return nil
}

// Put stores r atomically, replacing an earlier copy of the same run.
func (o *Outbox) Put(r *agentpb.RunResult) error {
	if err := checkRunID(r.GetRunId()); err != nil {
		return fmt.Errorf("put run result: %w", err)
	}
	raw, err := proto.Marshal(r)
	if err != nil {
		return fmt.Errorf("marshal run result: %w", err)
	}
	if err := writeFileAtomic(o.dir(), r.GetRunId()+outboxExt, raw, 0o600); err != nil {
		return fmt.Errorf("write run result: %w", err)
	}
	return nil
}

// Pending returns the stored results ordered by started_at, then run_id. A
// file that does not decode is renamed to <name>.corrupt, logged and skipped
// so it never blocks the delivery of the others.
func (o *Outbox) Pending() ([]*agentpb.RunResult, error) {
	out, err := readBuffered(o.dir(), o.log(), func() *agentpb.RunResult { return &agentpb.RunResult{} })
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b *agentpb.RunResult) int {
		return cmp.Or(
			a.GetStartedAt().AsTime().Compare(b.GetStartedAt().AsTime()),
			cmp.Compare(a.GetRunId(), b.GetRunId()),
		)
	})
	return out, nil
}

// readBuffered decodes every <id>.pb file in dir, in no particular order. A
// missing dir holds nothing; a file that does not decode is quarantined.
func readBuffered[T proto.Message](dir string, log *slog.Logger, newT func() T) ([]T, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read outbox: %w", err)
	}
	var out []T
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, outboxExt) {
			continue
		}
		m := newT()
		if err := readMessage(filepath.Join(dir, name), m); err != nil {
			quarantine(log, dir, name, err)
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

// readMessage decodes the file at path into m.
func readMessage(path string, m proto.Message) error {
	raw, err := os.ReadFile(path) //nolint:gosec // path is an outbox file named by a checked id or a directory listing
	if err != nil {
		return fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	if err := proto.Unmarshal(raw, m); err != nil {
		return fmt.Errorf("decode %s: %w", filepath.Base(path), err)
	}
	return nil
}

func quarantine(log *slog.Logger, dir, name string, cause error) {
	from := filepath.Join(dir, name)
	if err := os.Rename(from, from+corruptSuffix); err != nil {
		log.Error("outbox: cannot quarantine unreadable result", "file", name, "cause", cause, "err", err)
		return
	}
	log.Warn("outbox: quarantined unreadable result", "file", name+corruptSuffix, "cause", cause)
}

// Ack removes the result of runID. Acknowledging an unknown run is a no-op.
func (o *Outbox) Ack(runID string) error {
	if err := checkRunID(runID); err != nil {
		return fmt.Errorf("ack run result: %w", err)
	}
	if err := os.Remove(filepath.Join(o.dir(), runID+outboxExt)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove run result: %w", err)
	}
	return nil
}
