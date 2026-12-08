package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// Audit records that actor did action on object. actor is a username,
// "config" for changes from the config file or "system" for internal actions.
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

// ListAudit returns the newest audit entries first (at descending, then id
// descending). limit defaults to 50 and is capped at 500; a non-zero before
// returns only entries strictly older than it.
func (s *Service) ListAudit(ctx context.Context, limit int, before time.Time) ([]AuditEntry, error) {
	if limit <= 0 {
		limit = defaultAuditLimit
	}
	limit = min(limit, maxAuditLimit)
	var beforeMS any
	if !before.IsZero() {
		beforeMS = before.UnixMilli()
	}
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, at, actor, action, object, detail_json FROM audit
		 WHERE ?1 IS NULL OR at < ?1 ORDER BY at DESC, id DESC LIMIT ?2`, beforeMS, limit)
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
