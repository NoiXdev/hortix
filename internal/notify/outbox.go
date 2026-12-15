package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Status is the state of an outbox row.
type Status string

// A row is pending until it is sent, or failed after its last attempt.
const (
	StatusPending Status = "pending"
	StatusSent    Status = "sent"
	StatusFailed  Status = "failed"
)

// Delivery is the newest attempt over a channel: sent, failed for good, or
// pending while it is retried. At is the time of that attempt.
type Delivery struct {
	At     time.Time
	Status Status
	Error  string
}

// outboxRow is a due row as the dispatcher reads it. BadEvent is set when
// its event does not decode; such a row is never sent.
type outboxRow struct {
	ID, ChannelID string
	Event         Event
	Attempts      int
	BadEvent      error
}

// enqueue writes one pending row per channel in one transaction; a row that
// exists for the key and channel stays as it is. also, when set, runs in the
// same transaction before it commits.
func (s *Service) enqueue(ctx context.Context, ev Event, key string, channelIDs []string, also func(*sql.Tx) error) error {
	raw, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("encode event: %w", err)
	}
	now := s.Now().UnixMilli()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range channelIDs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO notify_outbox
			(id, channel_id, dedupe_key, event_json, status, next_attempt_at, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT (dedupe_key, channel_id) DO NOTHING`,
			uuid.NewString(), id, key, string(raw), StatusPending, now, now); err != nil {
			return fmt.Errorf("store outbox row: %w", err)
		}
	}
	if also != nil {
		if err := also(tx); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// due returns at most limit pending rows due at now, round-robin per agent
// and oldest first within an agent. A row whose event does not decode is
// returned too, with BadEvent set.
func (s *Service) due(ctx context.Context, now time.Time, limit int) ([]outboxRow, error) {
	// Round-robin per agent: each agent's oldest due row first, then each
	// agent's second, and so on, so one agent's flood cannot hold back
	// another agent's alerts. Within an agent rows keep their order.
	rows, err := s.DB.QueryContext(ctx, `SELECT id, channel_id, event_json, attempts FROM (
		SELECT id, channel_id, event_json, attempts, created_at,
		       ROW_NUMBER() OVER (PARTITION BY CASE WHEN json_valid(event_json) THEN json_extract(event_json, '$.agent_id') END ORDER BY created_at, id) AS turn
		FROM notify_outbox WHERE status = ? AND next_attempt_at <= ?)
		ORDER BY turn, created_at, id LIMIT ?`,
		StatusPending, now.UnixMilli(), limit)
	if err != nil {
		return nil, fmt.Errorf("read due rows: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []outboxRow
	for rows.Next() {
		var (
			r   outboxRow
			raw string
		)
		if err := rows.Scan(&r.ID, &r.ChannelID, &raw, &r.Attempts); err != nil {
			return nil, fmt.Errorf("read due row: %w", err)
		}
		if err := json.Unmarshal([]byte(raw), &r.Event); err != nil {
			r.BadEvent = fmt.Errorf("decode event: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read due rows: %w", err)
	}
	return out, nil
}

// markSent records a successful attempt.
func (s *Service) markSent(ctx context.Context, id string, at time.Time) error {
	ms := at.UnixMilli()
	if _, err := s.DB.ExecContext(ctx, `UPDATE notify_outbox SET status = ?, attempts = attempts + 1,
		last_error = '', sent_at = ?, last_attempt_at = ? WHERE id = ?`, StatusSent, ms, ms, id); err != nil {
		return fmt.Errorf("mark row sent: %w", err)
	}
	return nil
}

// markFailed records a failed attempt: the row is due again at next, or
// failed for good when next is nil.
func (s *Service) markFailed(ctx context.Context, id string, at time.Time, next *time.Time, msg string) error {
	status, nextMS := StatusFailed, at.UnixMilli()
	if next != nil {
		status, nextMS = StatusPending, next.UnixMilli()
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE notify_outbox SET status = ?, attempts = attempts + 1,
		next_attempt_at = ?, last_error = ?, last_attempt_at = ? WHERE id = ?`,
		status, nextMS, msg, at.UnixMilli(), id); err != nil {
		return fmt.Errorf("mark row failed: %w", err)
	}
	return nil
}

// LastDelivery returns the channel's newest attempted delivery: sent, failed,
// or pending with the error of its last attempt; nil before any attempt.
func (s *Service) LastDelivery(ctx context.Context, channelID string) (*Delivery, error) {
	var (
		d  Delivery
		at int64
	)
	err := s.DB.QueryRowContext(ctx, `SELECT status, last_error, last_attempt_at FROM notify_outbox
		WHERE channel_id = ? AND last_attempt_at IS NOT NULL
		ORDER BY last_attempt_at DESC, created_at DESC LIMIT 1`, channelID).Scan(&d.Status, &d.Error, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read last delivery: %w", err)
	}
	d.At = time.UnixMilli(at).UTC()
	return &d, nil
}

// OutboxCounts returns how many deliveries are pending, how many failed for
// good (ever) and how many of those failed for good with their last attempt
// at or after since.
func (s *Service) OutboxCounts(ctx context.Context, since time.Time) (pending, failed, failedSince int, err error) {
	err = s.DB.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(status = ?), 0), COALESCE(SUM(status = ?), 0),
			COALESCE(SUM(status = ? AND last_attempt_at >= ?), 0) FROM notify_outbox`,
		StatusPending, StatusFailed, StatusFailed, since.UnixMilli()).Scan(&pending, &failed, &failedSince)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("count outbox: %w", err)
	}
	return pending, failed, failedSince, nil
}

// DropAgent ends every pending row of agentID's events as failed with
// "agent revoked" and returns how many it ended. The hub calls it when it
// revokes the agent, so alerts the agent queued do not keep channels busy.
func (s *Service) DropAgent(ctx context.Context, agentID uuid.UUID) (int, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE notify_outbox SET status = ?, last_error = 'agent revoked'
		WHERE status = ? AND json_valid(event_json) AND json_extract(event_json, '$.agent_id') = ?`,
		StatusFailed, StatusPending, agentID.String())
	if err != nil {
		return 0, fmt.Errorf("drop agent notifications: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("drop agent notifications: %w", err)
	}
	return int(n), nil
}
