package hub

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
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
	// Undelivered reports that a Push error means the agent did not get the
	// message (offline, timed out): not a failure, the agent receives the
	// policy on its next OnConnect. Wire it to hubrpc.Undelivered.
	Undelivered func(err error) bool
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

// PolicyAck records the revision the agent applied. It is not compared with
// the current revision; the next PushAgent decides.
func (p *PolicyPusher) PolicyAck(ctx context.Context, agentID uuid.UUID, revision string) error {
	if _, err := p.DB.ExecContext(ctx,
		`UPDATE agents SET policy_revision_acked = ? WHERE id = ?`, revision, agentID.String()); err != nil {
		return fmt.Errorf("store policy ack: %w", err)
	}
	return nil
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

func (p *PolicyPusher) push(ctx context.Context, agentID uuid.UUID, force bool) error {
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
	if err != nil && p.Undelivered != nil && p.Undelivered(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("push policy: %w", err)
	}
	return nil
}
