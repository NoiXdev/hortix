package restores

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"filippo.io/age"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/hubkey"
)

// PlanRequest asks to plan restoring ArchiveKey (an archive of Job of
// SourceAgentID on target TargetID) onto the same job of TargetAgentID.
// By is the user asking. Printed or logged, it shows Key redacted.
type PlanRequest struct {
	SourceAgentID uuid.UUID
	Job           string
	ArchiveKey    string
	TargetID      string
	TargetAgentID uuid.UUID
	Selection     Selection
	// Key is an uploaded age identity ("" for none). It is a secret:
	// never store, log or echo it.
	Key string
	By  string
	// AllowUnverified lets an admin restore an archive the job's agent never
	// reported to this hub (Archive.Verified false), for example after the
	// hub's database was lost. Without it such an archive is refused.
	AllowUnverified bool
}

// redacted stands in for a key that is set.
const redacted = "[redacted]"

func (r PlanRequest) redactedKey() string {
	if r.Key == "" {
		return ""
	}
	return redacted
}

// String prints the request with its key redacted.
func (r PlanRequest) String() string {
	return fmt.Sprintf("{SourceAgentID:%s Job:%s ArchiveKey:%s TargetID:%s TargetAgentID:%s Selection:%+v Key:%s By:%s AllowUnverified:%t}",
		r.SourceAgentID, r.Job, r.ArchiveKey, r.TargetID, r.TargetAgentID, r.Selection, r.redactedKey(), r.By, r.AllowUnverified)
}

// GoString is String, so %#v redacts the key too.
func (r PlanRequest) GoString() string { return "restores.PlanRequest" + r.String() }

// LogValue logs the request with its key redacted.
func (r PlanRequest) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("source_agent_id", r.SourceAgentID.String()), slog.String("job", r.Job),
		slog.String("archive_key", r.ArchiveKey), slog.String("target_id", r.TargetID),
		slog.String("target_agent_id", r.TargetAgentID.String()), slog.Any("selection", r.Selection),
		slog.String("key", r.redactedKey()), slog.String("by", r.By), slog.Bool("allow_unverified", r.AllowUnverified),
	)
}

// HubKeyKept reports whether the hub keeps its private key, so a request
// needs no uploaded key.
func (o *Orchestrator) HubKeyKept(ctx context.Context) bool {
	_, err := o.HubKey(ctx)
	if err != nil && !errors.Is(err, hubkey.ErrNotKept) {
		o.log().WarnContext(ctx, "read the hub key", "error", err)
	}
	return err == nil
}

// identity returns the age identity for the agent: the uploaded key as the
// trimmed text given, else the hub key, else ErrKeyRequired.
func (o *Orchestrator) identity(ctx context.Context, key string) ([]byte, error) {
	if strings.TrimSpace(key) != "" {
		return uploadedKey(key)
	}
	id, err := o.HubKey(ctx)
	if errors.Is(err, hubkey.ErrNotKept) {
		return nil, ErrKeyRequired
	}
	if err != nil {
		// hubkey's errors never carry key material.
		return nil, fmt.Errorf("load the hub key: %w", err)
	}
	x, ok := id.(*age.X25519Identity)
	if !ok {
		return nil, fmt.Errorf("load the hub key: unexpected identity type %T", id)
	}
	return []byte(x.String()), nil
}

// uploadedKey returns key trimmed, with CRLF line ends made LF (a key
// file saved on Windows), or ErrBadKey when it holds no age identity.
func uploadedKey(key string) ([]byte, error) {
	k := strings.TrimSpace(strings.ReplaceAll(key, "\r\n", "\n"))
	ids, err := age.ParseIdentities(strings.NewReader(k))
	if err != nil || len(ids) == 0 {
		return nil, ErrBadKey
	}
	return []byte(k), nil
}
