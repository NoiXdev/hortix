package enroll

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// ErrUnknownToken means no enrollment token has the id.
var ErrUnknownToken = errors.New("unknown enrollment token")

// TokenInfo is an enrollment token as an admin sees it: never its secret.
type TokenInfo struct {
	ID                   uuid.UUID
	MaxUses, Uses        int
	ExpiresAt, CreatedAt time.Time
	CreatedBy            string
	RevokedAt            *time.Time
	// Agents are the agents that enrolled with the token.
	Agents []uuid.UUID
}

// ListTokens returns every enrollment token, newest first.
func (s *Service) ListTokens(ctx context.Context) ([]TokenInfo, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, max_uses, uses, expires_at, created_by, created_at, revoked_at
		 FROM enroll_tokens ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, fmt.Errorf("list enroll tokens: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []TokenInfo
	byID := map[string]int{}
	for rows.Next() {
		var (
			id               string
			ti               TokenInfo
			expires, created int64
			revoked          sql.NullInt64
		)
		if err := rows.Scan(&id, &ti.MaxUses, &ti.Uses, &expires, &ti.CreatedBy, &created, &revoked); err != nil {
			return nil, fmt.Errorf("scan enroll token: %w", err)
		}
		if ti.ID, err = uuid.Parse(id); err != nil {
			return nil, fmt.Errorf("parse enroll token id %q: %w", id, err)
		}
		ti.ExpiresAt, ti.CreatedAt = time.UnixMilli(expires).UTC(), time.UnixMilli(created).UTC()
		if revoked.Valid {
			r := time.UnixMilli(revoked.Int64).UTC()
			ti.RevokedAt = &r
		}
		byID[id] = len(out)
		out = append(out, ti)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list enroll tokens: %w", err)
	}
	if err := s.tokenAgents(ctx, out, byID); err != nil {
		return nil, err
	}
	return out, nil
}

// tokenAgents fills the agents each token enrolled.
func (s *Service) tokenAgents(ctx context.Context, out []TokenInfo, byID map[string]int) error {
	rows, err := s.db.QueryContext(ctx,
		`SELECT enroll_token_id, id FROM agents WHERE enroll_token_id IS NOT NULL ORDER BY enrolled_at, id`)
	if err != nil {
		return fmt.Errorf("list token agents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var tok, agent string
		if err := rows.Scan(&tok, &agent); err != nil {
			return fmt.Errorf("scan token agent: %w", err)
		}
		i, ok := byID[tok]
		if !ok {
			continue
		}
		id, err := uuid.Parse(agent)
		if err != nil {
			return fmt.Errorf("parse agent id %q: %w", agent, err)
		}
		out[i].Agents = append(out[i].Agents, id)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("list token agents: %w", err)
	}
	return nil
}

// RevokeToken revokes an enrollment token: no agent can enroll with it any
// more. Agents it already enrolled stay. Revoking a revoked token keeps its
// first revoke time.
func (s *Service) RevokeToken(ctx context.Context, id uuid.UUID) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE enroll_tokens SET revoked_at = COALESCE(revoked_at, ?) WHERE id = ?`,
		s.now().UnixMilli(), id.String())
	if err != nil {
		return fmt.Errorf("revoke enroll token: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrUnknownToken
	}
	return nil
}
