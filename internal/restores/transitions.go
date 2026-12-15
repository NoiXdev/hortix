package restores

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/target"
)

// The state changes. Each is a single compare-and-set UPDATE on the state
// it starts from, so concurrent callers (an API request and a stream
// message) never both win. The changes an agent reports apply only to
// restores that agent restores; another agent's restore, an unknown id and
// an id that is not a UUID are ErrNotFound.

// SetPlanned stores the agent's plan of a restore that is planning (and
// not expired): planned, or plan_failed with the agent's error when it
// reports one. Any other state is ErrState.
func (s *Store) SetPlanned(ctx context.Context, agentID uuid.UUID, m *agentpb.RestorePlanned) error {
	id, err := uuid.Parse(m.GetRestoreId())
	if err != nil {
		return ErrNotFound
	}
	state, plan := StatePlanned, any(nil)
	if m.GetError() != "" {
		state = StatePlanFailed
	} else {
		if plan, err = encodePlan(&Plan{Lines: m.GetLines(), Stop: m.GetStop(), Unmapped: m.GetUnmapped()}); err != nil {
			return err
		}
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE restores SET state = ?, plan_json = ?,
		manifest_json = COALESCE(?, manifest_json), error = ?, updated_at = ?
		WHERE id = ? AND target_agent_id = ? AND `+livePlanning,
		string(state), plan, blob(m.GetManifestJson()), m.GetError(), s.now().UnixMilli(),
		id.String(), agentID.String(), s.cutoff())
	if err != nil {
		return fmt.Errorf("store plan of restore %s: %w", id, err)
	}
	return s.changed(ctx, res, id, &agentID)
}

// MarkRunning moves a planned restore to running: the compare-and-set the
// hub wins before it sends RestoreRun. Any other state is ErrState.
func (s *Store) MarkRunning(ctx context.Context, id uuid.UUID) error {
	now := s.now().UnixMilli()
	res, err := s.DB.ExecContext(ctx, `UPDATE restores SET state = 'running', started_at = ?, updated_at = ?
		WHERE id = ? AND state = 'planned'`, now, now, id.String())
	if err != nil {
		return fmt.Errorf("mark restore %s running: %w", id, err)
	}
	return s.changed(ctx, res, id, nil)
}

// RevertToPlanned moves a running restore back to planned, for a
// RestoreRun that never reached the agent. Any other state is ErrState.
func (s *Store) RevertToPlanned(ctx context.Context, id uuid.UUID) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE restores SET state = 'planned', started_at = NULL, steps_json = '[]', updated_at = ?
		WHERE id = ? AND state = 'running'`, s.now().UnixMilli(), id.String())
	if err != nil {
		return fmt.Errorf("revert restore %s to planned: %w", id, err)
	}
	return s.changed(ctx, res, id, nil)
}

// AddProgress appends the reported stage to a running restore's steps; At
// defaults to now. Any other state is ErrState.
func (s *Store) AddProgress(ctx context.Context, agentID uuid.UUID, m *agentpb.RestoreProgress) error {
	id, err := uuid.Parse(m.GetRestoreId())
	if err != nil {
		return ErrNotFound
	}
	now := s.now()
	step, err := json.Marshal(stepJSON{Stage: m.GetStage(), Detail: m.GetDetail(), At: tsMillis(m.GetAt(), now)})
	if err != nil {
		return fmt.Errorf("encode progress of restore %s: %w", id, err)
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE restores SET steps_json = json_insert(steps_json, '$[#]', json(?)), updated_at = ?
		WHERE id = ? AND target_agent_id = ? AND state = 'running'`,
		string(step), now.UnixMilli(), id.String(), agentID.String())
	if err != nil {
		return fmt.Errorf("store progress of restore %s: %w", id, err)
	}
	return s.changed(ctx, res, id, &agentID)
}

// Finish stores the agent's result of a running restore: finished when ok,
// else failed. The agent's result is the truth, so a restore the hub
// marked interrupted (it gave it up on a reconnect while the agent went
// on) takes the result too; FromInterrupted then says so. New is true only
// for the call that ended it. A result for a restore that is final already
// otherwise (a duplicate) changes nothing and returns the stored row with
// a nil error, so the hub still acknowledges it; one for a restore that is
// not running yet is ErrState.
func (s *Store) Finish(ctx context.Context, agentID uuid.UUID, m *agentpb.RestoreResult) (Finished, error) {
	id, err := uuid.Parse(m.GetRestoreId())
	if err != nil {
		return Finished{}, ErrNotFound
	}
	from := StateRunning
	n, err := s.finishFrom(ctx, id, agentID, from, m)
	if err == nil && n == 0 {
		from = StateInterrupted
		n, err = s.finishFrom(ctx, id, agentID, from, m)
	}
	if err != nil {
		return Finished{}, err
	}
	r, err := s.getOwned(ctx, id, agentID)
	switch {
	case err != nil:
		return Finished{}, err
	case n == 1:
		return Finished{New: true, FromInterrupted: from == StateInterrupted, Restore: r}, nil
	case r.State.Final():
		return Finished{Restore: r}, nil
	}
	return Finished{Restore: r}, fmt.Errorf("result of restore %s while %s: %w", id, r.State, ErrState)
}

// finishFrom stores result m in restore id of agentID if it is in state
// from: the compare-and-set of Finish. It returns the rows changed.
func (s *Store) finishFrom(ctx context.Context, id, agentID uuid.UUID, from State, m *agentpb.RestoreResult) (int64, error) {
	state := StateFailed
	if m.GetOk() {
		state = StateFinished
	}
	now := s.now()
	var started any
	if ts := m.GetStartedAt(); ts.CheckValid() == nil {
		started = ts.AsTime().UnixMilli()
	}
	safetyKey, safetyManifest, safetyDigest, err := s.ownSafety(ctx, id, agentID, m)
	if err != nil {
		return 0, err
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE restores SET state = ?, error = ?, safety_archive_key = ?,
		safety_manifest_json = ?, safety_archive_sha256 = ?, left_stopped = ?, started_at = COALESCE(?, started_at), finished_at = ?, updated_at = ?
		WHERE id = ? AND target_agent_id = ? AND state = ?`,
		string(state), m.GetError(), safetyKey, blob(safetyManifest), safetyDigest, m.GetContainersLeftStopped(),
		started, tsMillis(m.GetFinishedAt(), now), now.UnixMilli(), id.String(), agentID.String(), string(from))
	if err != nil {
		return 0, fmt.Errorf("store result of restore %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count stored result of restore %s: %w", id, err)
	}
	return n, nil
}

// Interrupt ends the restores of agentID that are not listed in inFlight
// (the ids of the restores the agent still has) and that are planning
// (within the expiry) since before connectedAt or running since before
// connectedAt: a running one becomes interrupted with errInterrupted, a
// planning one plan_failed with errPlanDisconnected (a plan changes
// nothing on the host). connectedAt is when the agent's current connection
// began: a restore planned or started on it may be missing from the
// agent's report, which the agent took before that message arrived. It
// returns the changed rows. A listed or final restore is left as it is.
func (s *Store) Interrupt(ctx context.Context, agentID uuid.UUID, inFlight []string, connectedAt time.Time) ([]Restore, error) {
	keep := map[string]bool{}
	for _, raw := range inFlight {
		if id, err := uuid.Parse(raw); err == nil {
			keep[id.String()] = true
		}
	}
	return s.interrupt(ctx, agentID, keep, connectedAt.UnixMilli())
}

// Abandon ends every active restore of agentID, which was revoked and will
// never report again: a running one becomes interrupted with
// errInterrupted, a planning one (within the expiry) plan_failed with
// errPlanDisconnected. It returns the changed rows; a planned or final
// restore is left as it is.
func (s *Store) Abandon(ctx context.Context, agentID uuid.UUID) ([]Restore, error) {
	return s.interrupt(ctx, agentID, nil, math.MaxInt64)
}

// interrupt ends the restores of agentID not in keep that are planning
// since before conn or running since before it (unix ms).
func (s *Store) interrupt(ctx context.Context, agentID uuid.UUID, keep map[string]bool, conn int64) ([]Restore, error) {
	candidates, err := s.unfinishedBefore(ctx, agentID, conn)
	if err != nil {
		return nil, err
	}
	var out []Restore
	for _, c := range candidates {
		if keep[c.ID.String()] {
			continue
		}
		changed, err := s.interruptOne(ctx, c, conn)
		if err != nil {
			return nil, err
		}
		if !changed {
			continue
		}
		r, err := s.Get(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// interruptOne ends candidate c of Interrupt, unless its result came in
// meanwhile, it was started again on the new connection or, planning, it
// expired: the compare-and-set then matches no row and changed is false.
func (s *Store) interruptOne(ctx context.Context, c Restore, conn int64) (changed bool, err error) {
	now := s.now().UnixMilli()
	var res sqlResult
	if c.State == StatePlanning {
		res, err = s.DB.ExecContext(ctx, `UPDATE restores SET state = 'plan_failed', error = ?, updated_at = ?
			WHERE id = ? AND state = 'planning' AND created_at < ? AND `+livePlanning,
			errPlanDisconnected, now, c.ID.String(), conn, s.cutoff())
	} else {
		res, err = s.DB.ExecContext(ctx, `UPDATE restores SET state = 'interrupted', error = ?, finished_at = ?, updated_at = ?
			WHERE id = ? AND state = 'running' AND started_at < ?`,
			errInterrupted, now, now, c.ID.String(), conn)
	}
	if err != nil {
		return false, fmt.Errorf("interrupt restore %s: %w", c.ID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("count interrupted restore %s: %w", c.ID, err)
	}
	return n > 0, nil
}

// beforeConnect matches a restore planning since before the connection or
// running since before it; both ? are the connection's start (unix ms).
const beforeConnect = `((state = 'planning' AND created_at < ?) OR (state = 'running' AND started_at < ?))`

// unfinishedBefore returns the restores of agentID that are planning
// (within the expiry) or running since before conn (unix ms).
func (s *Store) unfinishedBefore(ctx context.Context, agentID uuid.UUID, conn int64) ([]Restore, error) {
	rows, err := s.DB.QueryContext(ctx, selectRestore+` WHERE target_agent_id = ? AND (state = 'running' OR `+livePlanning+`)
		AND `+beforeConnect, agentID.String(), s.cutoff(), conn, conn)
	if err != nil {
		return nil, fmt.Errorf("list unfinished restores of %s: %w", agentID, err)
	}
	defer func() { _ = rows.Close() }()
	var out []Restore
	for rows.Next() {
		r, err := s.scan(rows)
		if err != nil {
			return nil, fmt.Errorf("list unfinished restores of %s: %w", agentID, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list unfinished restores of %s: %w", agentID, err)
	}
	return out, nil
}

// sqlResult is the part of sql.Result changed reads.
type sqlResult interface {
	RowsAffected() (int64, error)
}

// changed turns an UPDATE that matched no row into ErrNotFound (no such
// restore, or with owner set one that owner does not restore) or ErrState.
func (s *Store) changed(ctx context.Context, res sqlResult, id uuid.UUID, owner *uuid.UUID) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count changed restore %s: %w", id, err)
	}
	if n > 0 {
		return nil
	}
	if owner != nil {
		_, err = s.getOwned(ctx, id, *owner)
	} else {
		_, err = s.Get(ctx, id)
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("restore %s: %w", id, ErrState)
}

// stepJSON is a Step in steps_json; At is unix milliseconds.
type stepJSON struct {
	Stage  string `json:"stage"`
	Detail string `json:"detail,omitempty"`
	At     int64  `json:"at"`
}

func encodeSteps(steps []Step) (string, error) {
	out := make([]stepJSON, 0, len(steps))
	for _, st := range steps {
		out = append(out, stepJSON{Stage: st.Stage, Detail: st.Detail, At: st.At.UnixMilli()})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("encode restore steps: %w", err)
	}
	return string(b), nil
}

func decodeSteps(raw string) ([]Step, error) {
	var in []stepJSON
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return nil, err
	}
	out := make([]Step, 0, len(in))
	for _, st := range in {
		out = append(out, Step{Stage: st.Stage, Detail: st.Detail, At: fromMillis(st.At)})
	}
	return out, nil
}

// encodePlan returns plan_json for p: NULL for nil.
func encodePlan(p *Plan) (any, error) {
	if p == nil {
		return nil, nil
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil, fmt.Errorf("encode restore plan: %w", err)
	}
	return string(b), nil
}

// tsMillis is ts in unix milliseconds, or fallback's when ts is unset or
// invalid (outside 0001..9999 or with bad nanos): an agent's time must not
// make the restore unrenderable.
func tsMillis(ts *timestamppb.Timestamp, fallback time.Time) int64 {
	if ts.CheckValid() != nil {
		return fallback.UnixMilli()
	}
	return ts.AsTime().UnixMilli()
}

// ownSafety returns the safety archive of result m when its key is a
// pre-restore archive of the restore's own agent and job
// ("<agent>/<job>/pre-restore/<job>-<time>.tar.zst.age"); otherwise none,
// so an agent cannot attach a manifest to another agent's archive.
func (s *Store) ownSafety(ctx context.Context, id, agentID uuid.UUID, m *agentpb.RestoreResult) (string, []byte, string, error) {
	key := m.GetSafetyArchiveKey()
	if key == "" {
		return "", nil, "", nil
	}
	var job string
	err := s.DB.QueryRowContext(ctx, `SELECT job FROM restores WHERE id = ? AND target_agent_id = ?`,
		id.String(), agentID.String()).Scan(&job)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, "", nil // not this agent's restore: the update changes nothing
	}
	if err != nil {
		return "", nil, "", fmt.Errorf("read restore %s: %w", id, err)
	}
	a, ok := archiveOf(target.ObjectInfo{Key: key}, agentID.String()+"/"+job+"/", job)
	if !ok || a.Kind != KindPreRestore {
		return "", nil, "", nil
	}
	return key, m.GetSafetyManifestJson(), m.GetSafetyArchiveSha256(), nil
}
