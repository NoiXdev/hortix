package enroll

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/ca"
)

// agentColumns is the column list scanAgent reads.
const agentColumns = `id, name, version, last_seen_at, revoked_at, enrolled_at, timezone`

type rowScanner interface{ Scan(dest ...any) error }

func scanAgent(r rowScanner) (Agent, error) {
	var (
		a                 Agent
		id                string
		lastSeen, revoked sql.NullInt64
		enrolled          int64
	)
	if err := r.Scan(&id, &a.Name, &a.Version, &lastSeen, &revoked, &enrolled, &a.Timezone); err != nil {
		return Agent{}, fmt.Errorf("scan agent: %w", err)
	}
	var err error
	if a.ID, err = uuid.Parse(id); err != nil {
		return Agent{}, fmt.Errorf("parse agent id: %w", err)
	}
	a.LastSeenAt, a.RevokedAt = millis(lastSeen), millis(revoked)
	a.EnrolledAt = time.UnixMilli(enrolled).UTC()
	return a, nil
}

// GetAgent returns one agent, revoked or not; ErrUnknownAgent if there is
// none.
func (s *Service) GetAgent(ctx context.Context, agentID uuid.UUID) (Agent, error) {
	a, err := scanAgent(s.db.QueryRowContext(ctx,
		`SELECT `+agentColumns+` FROM agents WHERE id = ?`, agentID.String()))
	if errors.Is(err, sql.ErrNoRows) {
		return Agent{}, ErrUnknownAgent
	}
	if err != nil {
		return Agent{}, fmt.Errorf("get agent: %w", err)
	}
	return a, nil
}

// RenameAgent changes the agent's display name. The name is checked as in
// Claim (ca.ErrInvalidInput); an unknown agent is ErrUnknownAgent and a
// revoked one ErrAgentRevoked.
func (s *Service) RenameAgent(ctx context.Context, agentID uuid.UUID, name string) error {
	if err := ca.CheckAgentName(name); err != nil {
		return fmt.Errorf("rename agent: %w", err)
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET name = ? WHERE id = ? AND revoked_at IS NULL`, name, agentID.String())
	if err != nil {
		return fmt.Errorf("rename agent: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("rename agent: %w", err)
	} else if n == 1 {
		return nil
	}
	if _, err := s.GetAgent(ctx, agentID); err != nil {
		return fmt.Errorf("rename agent: %w", err)
	}
	return fmt.Errorf("rename agent: %w", ErrAgentRevoked)
}
