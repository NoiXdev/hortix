package runs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Running reports whether the job's newest run is running. Skipped_busy
// and missed runs are left aside: a run-now or a schedule that found the
// job busy, or a slot the hub recorded as missed, may be newer than the
// run still in progress.
func (s *Service) Running(ctx context.Context, key JobKey) (bool, error) {
	var status string
	err := s.DB.QueryRowContext(ctx, `SELECT status FROM runs
		WHERE agent_id = ? AND job = ? AND status NOT IN ('skipped_busy', 'missed')
		ORDER BY started_at DESC, id LIMIT 1`, key.AgentID.String(), key.Job).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find the last run of %s/%s: %w", key.AgentID, key.Job, err)
	}
	return Status(status) == StatusRunning, nil
}
