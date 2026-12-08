package hub

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/delivery"
)

// This package cannot import catalog or hubrpc (their tests import it), so the
// pusher depends on the small interfaces below; *catalog.Catalog and
// *hubrpc.Registry satisfy them.

// agentPusher is the part of *hubrpc.Registry the pusher uses.
type agentPusher interface {
	Push(agentID uuid.UUID, m *agentpb.HubMessage) error
	Online(agentID uuid.UUID) bool
}

// effectiveSource is the part of *catalog.Catalog the pusher uses.
type effectiveSource interface {
	Effective(ctx context.Context, agentID uuid.UUID, recipients []string, timezone string) (*agentpb.EffectivePolicy, error)
}

// PolicyPusher computes each agent's effective policy and pushes it over the
// live stream when it changed. It provides the OnConnect and PolicyAck parts
// of the hub's stream sink.
//
// The effective policy holds secrets in plain text: it only travels over the
// agent's mTLS stream, and neither it nor its revision is logged or put into
// an error.
type PolicyPusher struct {
	DB       *sql.DB
	Catalog  effectiveSource
	Registry agentPusher
	// Recipients returns the age recipients agents encrypt archives to.
	Recipients func(ctx context.Context) ([]string, error)
	// Timezone returns the agent's schedule timezone ("" = the default).
	Timezone func(agentID uuid.UUID) string
	// Log receives failures of the pushes PolicyAck triggers (nil: discard).
	Log *slog.Logger

	mu       sync.Mutex
	agents   map[uuid.UUID]*agentState
	rechecks sync.WaitGroup // running recheck goroutines
}

// agentState serialises one agent's pushes and tracks its ack recheck.
type agentState struct {
	push sync.Mutex // held from computing the policy until it is sent
	// Guarded by PolicyPusher.mu: a recheck goroutine is running, and
	// another ack arrived while it ran.
	rechecking, again bool
}

func (p *PolicyPusher) state(agentID uuid.UUID) *agentState {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.agents == nil {
		p.agents = map[uuid.UUID]*agentState{}
	}
	st, ok := p.agents[agentID]
	if !ok {
		st = &agentState{}
		p.agents[agentID] = st
	}
	return st
}

// OnConnect pushes the current policy whatever the agent acked before: it may
// have lost its cache.
func (p *PolicyPusher) OnConnect(ctx context.Context, agentID uuid.UUID) error {
	return p.push(ctx, agentID, true)
}

// PushAgent pushes the agent's effective policy when its revision differs from
// the last acked one. An offline agent, or one whose push timed out, is not an
// error: it gets the policy on its next OnConnect.
func (p *PolicyPusher) PushAgent(ctx context.Context, agentID uuid.UUID) error {
	return p.push(ctx, agentID, false)
}

// PolicyAck records the revision the agent applied, then rechecks it against
// the current revision in the background and pushes the current policy when
// they differ (an ack of a policy that was overtaken by a change). The
// recheck never runs on the caller's goroutine, which is the stream's
// receive loop. At most one recheck per agent runs; acks that arrive while
// it runs cause one more pass. The loop ends once the agent acks the current
// revision, since PushAgent skips an unchanged one.
func (p *PolicyPusher) PolicyAck(ctx context.Context, agentID uuid.UUID, revision string) error {
	if _, err := p.DB.ExecContext(ctx,
		`UPDATE agents SET policy_revision_acked = ? WHERE id = ?`, revision, agentID.String()); err != nil {
		return fmt.Errorf("store policy ack: %w", err)
	}
	p.recheck(ctx, agentID)
	return nil
}

// recheck starts the agent's recheck goroutine unless one is running. It
// runs under the stream's ctx: once the stream ends, the next OnConnect
// pushes the current policy anyway.
func (p *PolicyPusher) recheck(ctx context.Context, agentID uuid.UUID) {
	st := p.state(agentID)
	p.mu.Lock()
	if st.rechecking {
		st.again = true
		p.mu.Unlock()
		return
	}
	st.rechecking = true
	p.rechecks.Add(1)
	p.mu.Unlock()
	go func() {
		defer p.rechecks.Done()
		for {
			if err := p.PushAgent(ctx, agentID); err != nil && ctx.Err() == nil {
				p.log().WarnContext(ctx, "push policy after ack", "agent_id", agentID.String(), "error", err)
			}
			p.mu.Lock()
			if !st.again || ctx.Err() != nil {
				st.rechecking, st.again = false, false
				p.mu.Unlock()
				return
			}
			st.again = false
			p.mu.Unlock()
		}
	}()
}

func (p *PolicyPusher) log() *slog.Logger {
	if p.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return p.Log
}

// PushAll runs PushAgent for every online agent that is not revoked. It
// continues past failures and returns them joined.
func (p *PolicyPusher) PushAll(ctx context.Context) error {
	ids, err := p.activeAgents(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if !p.Registry.Online(id) {
			continue
		}
		if err := p.PushAgent(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("push policy to agent %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

func (p *PolicyPusher) activeAgents(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := p.DB.QueryContext(ctx, `SELECT id FROM agents WHERE revoked_at IS NULL`)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []uuid.UUID
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("scan agent id: %w", err)
		}
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, fmt.Errorf("parse agent id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	return ids, nil
}

// push computes and sends the agent's policy. The agent's push lock is held
// across both, so concurrent pushes reach the agent in the order they
// computed: the last one sent is the newest.
func (p *PolicyPusher) push(ctx context.Context, agentID uuid.UUID, force bool) error {
	st := p.state(agentID)
	st.push.Lock()
	defer st.push.Unlock()
	var recipients []string
	if p.Recipients != nil {
		var err error
		if recipients, err = p.Recipients(ctx); err != nil {
			return fmt.Errorf("load recipients: %w", err)
		}
	}
	tz := ""
	if p.Timezone != nil {
		tz = p.Timezone(agentID)
	}
	eff, err := p.Catalog.Effective(ctx, agentID, recipients, tz)
	if err != nil {
		return fmt.Errorf("compute effective policy: %w", err)
	}
	if !p.Registry.Online(agentID) {
		return nil
	}
	if !force {
		var acked string
		if err := p.DB.QueryRowContext(ctx,
			`SELECT policy_revision_acked FROM agents WHERE id = ?`, agentID.String()).Scan(&acked); err != nil {
			return fmt.Errorf("read acked policy revision: %w", err)
		}
		if acked == eff.GetRevision() {
			return nil
		}
	}
	payload, err := proto.Marshal(eff)
	if err != nil {
		return fmt.Errorf("marshal effective policy: %w", err)
	}
	err = p.Registry.Push(agentID, &agentpb.HubMessage{Body: &agentpb.HubMessage_Policy{
		Policy: &agentpb.Policy{Revision: eff.GetRevision(), Payload: payload}}})
	// Offline or timed out: not a failure; the agent receives the policy on
	// its next OnConnect. An error from OnConnect would end a healthy stream.
	if errors.Is(err, delivery.ErrAgentOffline) || errors.Is(err, delivery.ErrPushTimeout) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("push policy: %w", err)
	}
	return nil
}
