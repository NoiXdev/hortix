package monitor

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/enroll"
	"github.com/noixdev/hortix/internal/notify"
)

// agentWatch is an agent's agent_watch row: whether agent_offline was sent,
// for the outage that began at offlineSince.
type agentWatch struct {
	offlineSince time.Time
	notified     bool
}

// checkAgents applies the offline rule to every agent that is not revoked.
// Revoked and deleted agents lose their row and are never alerted on.
func (m *Monitor) checkAgents(ctx context.Context, now time.Time) error {
	agents, err := m.Enroll.ListAgents(ctx)
	if err != nil {
		return fmt.Errorf("check offline agents: %w", err)
	}
	watches, err := m.agentWatches(ctx)
	if err != nil {
		return err
	}
	var errs []error
	watched := map[uuid.UUID]bool{}
	for _, a := range agents {
		if a.RevokedAt != nil {
			continue
		}
		watched[a.ID] = true
		if err := m.checkAgent(ctx, now, a, watches[a.ID]); err != nil {
			errs = append(errs, fmt.Errorf("check agent %s: %w", a.ID, err))
		}
	}
	for id := range watches {
		if !watched[id] {
			if _, err := m.DB.ExecContext(ctx, `DELETE FROM agent_watch WHERE agent_id = ?`, id.String()); err != nil {
				errs = append(errs, fmt.Errorf("drop watch of agent %s: %w", id, err))
			}
		}
	}
	return errors.Join(errs...)
}

// checkAgent applies the offline rule to one agent:
//
//   - an agent without a live stream for more than offlineAfter, counted
//     from the later of its last heartbeat (else its enrollment) and the
//     hub start, is offline: agent_offline once per outage, with the dedupe
//     key "offline:<agent>:<since unix>";
//   - an alerted agent with a live stream is back: agent_online, with the
//     dedupe key "online:<agent>:<online-since unix>".
//
// The row only changes once the event is queued.
func (m *Monitor) checkAgent(ctx context.Context, now time.Time, a enroll.Agent, w agentWatch) error {
	onlineSince, online := m.Online.OnlineSince(a.ID)
	switch {
	case online && w.notified:
		since := w.offlineSince
		ev := notify.Event{Kind: notify.KindAgentOnline, At: now, AgentID: a.ID, AgentName: a.Name, Since: &since}
		if err := m.Notify.Emit(ctx, ev, fmt.Sprintf("online:%s:%d", a.ID, onlineSince.Unix())); err != nil {
			return err
		}
		m.log().LogAttrs(ctx, slog.LevelInfo, "agent back online",
			slog.String("agent_id", a.ID.String()), slog.Time("offline_since", since))
		return m.setAgentWatch(ctx, a.ID, agentWatch{})
	case !online && !w.notified:
		since, off := Offline(a, false, m.Started, now)
		if !off {
			return nil
		}
		ev := notify.Event{Kind: notify.KindAgentOffline, At: now, AgentID: a.ID, AgentName: a.Name, Since: &since}
		if err := m.Notify.Emit(ctx, ev, fmt.Sprintf("offline:%s:%d", a.ID, since.Unix())); err != nil {
			return err
		}
		m.log().LogAttrs(ctx, slog.LevelWarn, "agent offline",
			slog.String("agent_id", a.ID.String()), slog.Time("since", since))
		return m.setAgentWatch(ctx, a.ID, agentWatch{offlineSince: since, notified: true})
	}
	return nil
}

// Offline applies the offline rule to an agent: without a live stream for
// more than the offline limit, counted from the later of its last heartbeat
// (else its enrollment) and the hub start, it is offline. since is where
// that count began.
func Offline(a enroll.Agent, online bool, started, now time.Time) (since time.Time, offline bool) {
	since = started
	if seen := lastContact(a); seen.After(since) {
		since = seen
	}
	return since, !online && now.Sub(since) > offlineAfter
}

// lastContact is the agent's last heartbeat, else its enrollment.
func lastContact(a enroll.Agent) time.Time {
	if a.LastSeenAt != nil {
		return *a.LastSeenAt
	}
	return a.EnrolledAt
}

func (m *Monitor) setAgentWatch(ctx context.Context, id uuid.UUID, w agentWatch) error {
	var since sql.NullInt64
	if w.notified {
		since = sql.NullInt64{Int64: millis(w.offlineSince), Valid: true}
	}
	if _, err := m.DB.ExecContext(ctx, `INSERT INTO agent_watch (agent_id, offline_since, notified)
		VALUES (?, ?, ?) ON CONFLICT (agent_id) DO UPDATE SET
			offline_since = excluded.offline_since, notified = excluded.notified`,
		id.String(), since, w.notified); err != nil {
		return fmt.Errorf("store watch of agent %s: %w", id, err)
	}
	return nil
}

// agentWatches reads every agent_watch row.
func (m *Monitor) agentWatches(ctx context.Context) (map[uuid.UUID]agentWatch, error) {
	rows, err := m.DB.QueryContext(ctx, `SELECT agent_id, offline_since, notified FROM agent_watch`)
	if err != nil {
		return nil, fmt.Errorf("read agent watches: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[uuid.UUID]agentWatch{}
	for rows.Next() {
		var agent string
		var since sql.NullInt64
		var w agentWatch
		if err := rows.Scan(&agent, &since, &w.notified); err != nil {
			return nil, fmt.Errorf("read agent watches: %w", err)
		}
		id, err := parseAgent(agent)
		if err != nil {
			return nil, fmt.Errorf("read agent watches: %w", err)
		}
		if since.Valid {
			w.offlineSince = fromMillis(since.Int64)
		}
		out[id] = w
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read agent watches: %w", err)
	}
	return out, nil
}
