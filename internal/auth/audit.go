package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// Audit records that actor did action on object. actor is a username,
// "config" for changes from the config file, "cli" for the command line on
// the hub host or "system" for internal actions.
// detail is stored as JSON.
//
// detail must never carry secrets (passwords, hashes, tokens, keys, target
// credentials): pass a redacted struct holding only what an operator may read.
func (s *Service) Audit(ctx context.Context, actor, action, object string, detail any) error {
	return insertAudit(ctx, s.DB, s.Now(), actor, action, object, detail)
}

func insertAudit(ctx context.Context, db execer, at time.Time, actor, action, object string, detail any) error {
	js, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("audit %s: encode detail: %w", action, err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO audit(at, actor, action, object, detail_json) VALUES(?, ?, ?, ?, ?)`,
		at.UnixMilli(), actor, action, object, string(js)); err != nil {
		return fmt.Errorf("audit %s: insert: %w", action, err)
	}
	return nil
}

// AuditEntry is one row of the audit log. Detail is the stored JSON.
type AuditEntry struct {
	ID                    int64
	At                    time.Time
	Actor, Action, Object string
	Detail                json.RawMessage
}

// AuditFilter selects a page of the audit log for ListAudit. Limit defaults
// to 50 and is capped at 500. A non-zero Before returns only entries older
// than it; with BeforeID as well, it is a keyset cursor and returns the
// entries after the entry (Before, BeforeID) in ListAudit's order, so
// entries sharing a millisecond are neither skipped nor repeated.
type AuditFilter struct {
	Limit    int
	Before   time.Time
	BeforeID int64
}

// ListAudit returns the newest audit entries first (at descending, then id
// descending).
func (s *Service) ListAudit(ctx context.Context, f AuditFilter) ([]AuditEntry, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = defaultAuditLimit
	}
	limit = min(limit, maxAuditLimit)
	var beforeMS, beforeID any
	if !f.Before.IsZero() {
		beforeMS = f.Before.UnixMilli()
		if f.BeforeID != 0 {
			beforeID = f.BeforeID
		}
	}
	// The cursor condition mirrors the order: at DESC, then id DESC.
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, at, actor, action, object, detail_json FROM audit
		 WHERE ?1 IS NULL OR at < ?1 OR (?3 IS NOT NULL AND at = ?1 AND id < ?3)
		 ORDER BY at DESC, id DESC LIMIT ?2`, beforeMS, limit, beforeID)
	if err != nil {
		return nil, fmt.Errorf("list audit: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []AuditEntry
	for rows.Next() {
		var (
			e      AuditEntry
			at     int64
			detail string
		)
		if err := rows.Scan(&e.ID, &at, &e.Actor, &e.Action, &e.Object, &detail); err != nil {
			return nil, fmt.Errorf("list audit: scan: %w", err)
		}
		e.At, e.Detail = msTime(at), json.RawMessage(detail)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list audit: %w", err)
	}
	return out, nil
}

// ListAudit page sizes.
const (
	defaultAuditLimit = 50
	maxAuditLimit     = 500
)
