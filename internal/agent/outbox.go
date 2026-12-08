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
func checkRunID(id string) error {
	u, err := uuid.Parse(id)
	if err != nil || u.String() != id {
		return fmt.Errorf("invalid run id %q", id)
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
	entries, err := os.ReadDir(o.dir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read outbox: %w", err)
	}
	var out []*agentpb.RunResult
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, outboxExt) {
			continue
		}
		r, err := o.read(name)
		if err != nil {
			o.quarantine(name, err)
			continue
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b *agentpb.RunResult) int {
		return cmp.Or(
			a.GetStartedAt().AsTime().Compare(b.GetStartedAt().AsTime()),
			cmp.Compare(a.GetRunId(), b.GetRunId()),
		)
	})
	return out, nil
}

func (o *Outbox) read(name string) (*agentpb.RunResult, error) {
	raw, err := os.ReadFile(filepath.Join(o.dir(), name)) //nolint:gosec // name comes from listing the outbox directory
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	r := &agentpb.RunResult{}
	if err := proto.Unmarshal(raw, r); err != nil {
		return nil, fmt.Errorf("decode %s: %w", name, err)
	}
	return r, nil
}

func (o *Outbox) quarantine(name string, cause error) {
	from := filepath.Join(o.dir(), name)
	if err := os.Rename(from, from+corruptSuffix); err != nil {
		o.log().Error("outbox: cannot quarantine unreadable result", "file", name, "cause", cause, "err", err)
		return
	}
	o.log().Warn("outbox: quarantined unreadable result", "file", name+corruptSuffix, "cause", cause)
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
