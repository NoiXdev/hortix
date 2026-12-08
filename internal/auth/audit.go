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
