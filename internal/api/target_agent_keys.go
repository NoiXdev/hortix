package api

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/catalog"
)

// agentKeyView tells that an agent has its own login for a target; the
// login itself is never returned.
type agentKeyView struct {
	AgentID   uuid.UUID `json:"agent_id" format:"uuid"`
	Agent     string    `json:"agent" doc:"The agent's name"`
	UpdatedAt time.Time `json:"updated_at"`
}

type agentKeyPath struct {
	ID    string `path:"id"`
	Agent string `path:"agent" doc:"Agent id"`
}

type setAgentKeyInput struct {
	ID    string `path:"id"`
	Agent string `path:"agent" doc:"Agent id"`
	Body  struct {
		AccessKey  string `json:"access_key,omitempty" doc:"S3: write-only; required"`
		SecretKey  string `json:"secret_key,omitempty" doc:"S3: write-only; required"`
		User       string `json:"user,omitempty" doc:"SFTP: the login; omitted keeps the target's user"`
		PrivateKey string `json:"private_key,omitempty" doc:"SFTP: write-only; required"`
	}
}

// agentKeyAudit is the audit detail of an agent key change; it never holds
// the key.
type agentKeyAudit struct {
	TargetID string `json:"target_id"`
	AgentID  string `json:"agent_id"`
}

func (s *server) agentKeyRoutes() {
	route(s, admin, huma.Operation{
		OperationID: "set-target-agent-key", Method: http.MethodPut, Path: "/targets/{id}/agent-keys/{agent}", DefaultStatus: http.StatusNoContent,
		Summary: "Give an agent its own login for a target, used in place of the shared one",
	}, s.setAgentKey)
	route(s, admin, huma.Operation{
		OperationID: "delete-target-agent-key", Method: http.MethodDelete, Path: "/targets/{id}/agent-keys/{agent}", DefaultStatus: http.StatusNoContent,
		Summary: "Remove an agent's own login for a target; it gets the shared one again",
	}, s.deleteAgentKey)
}

func (s *server) setAgentKey(ctx context.Context, in *setAgentKeyInput) (*struct{}, error) {
	agentID, err := uuid.Parse(in.Agent)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity("agent must be an agent id (UUID)")
	}
	b := in.Body
	k := catalog.AgentKey{AccessKey: b.AccessKey, SecretKey: b.SecretKey, User: b.User, PrivateKey: b.PrivateKey}
	if err := s.d.Catalog.SetTargetAgentKey(ctx, in.ID, agentID, k); err != nil {
		return nil, catalogErr(err)
	}
	s.agentKeyChanged(ctx, "target.agent_key.set", in.ID, agentID)
	return nil, nil
}

func (s *server) deleteAgentKey(ctx context.Context, in *agentKeyPath) (*struct{}, error) {
	agentID, err := uuid.Parse(in.Agent)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity("agent must be an agent id (UUID)")
	}
	if err := s.d.Catalog.DeleteTargetAgentKey(ctx, in.ID, agentID); err != nil {
		return nil, catalogErr(err)
	}
	s.agentKeyChanged(ctx, "target.agent_key.delete", in.ID, agentID)
	return nil, nil
}

// agentKeyChanged audits an agent key change and pushes the one agent's
// policy.
func (s *server) agentKeyChanged(ctx context.Context, action, targetID string, agentID uuid.UUID) {
	s.audit(ctx, actor(ctx), action, targetID, agentKeyAudit{TargetID: targetID, AgentID: agentID.String()})
	s.pushAgentAsync(ctx, action, agentID)
}

func agentKeyViews(keys []catalog.AgentKeyInfo) []agentKeyView {
	out := make([]agentKeyView, 0, len(keys))
	for _, k := range keys {
		out = append(out, agentKeyView{AgentID: k.AgentID, Agent: k.Agent, UpdatedAt: k.UpdatedAt})
	}
	return out
}
