package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/ca"
	"github.com/noixdev/hortix/internal/enroll"
)

// Enrollment token limits.
const (
	defaultTokenUses = 1
	defaultTokenTTL  = 24 * time.Hour
	minTokenTTL      = 5 * time.Minute
	maxTokenTTL      = 720 * time.Hour
)

// agentView is an enrolled agent.
type agentView struct {
	ID         string     `json:"id" format:"uuid"`
	Name       string     `json:"name"`
	Version    string     `json:"version"`
	Online     bool       `json:"online"`
	LastSeenAt *time.Time `json:"last_seen_at" nullable:"true"`
	Revoked    bool       `json:"revoked"`
}

// AgentView is agentView under an exported name: huma merges only exported
// embedded fields, and agentDetailView needs that.
type AgentView = agentView

// agentDetailView is one agent with what its host page needs.
type agentDetailView struct {
	AgentView
	CreatedAt  time.Time           `json:"created_at" doc:"When the agent enrolled"`
	Timezone   string              `json:"timezone" doc:"The zone the agent evaluates schedules in; empty while unknown"`
	Orphans    []problemView       `json:"orphans" doc:"Label problems of containers that belong to no job"`
	Encryption agentEncryptionView `json:"encryption" doc:"The keys this host's archives are encrypted to"`
}

type agentDetailOutput struct {
	Body agentDetailView
}

type renameAgentInput struct {
	ID   string `path:"id"`
	Body struct {
		Name string `json:"name" doc:"The new display name, 1-64 characters"`
	}
}

type agentsOutput struct {
	Body struct {
		Agents []agentView `json:"agents"`
	}
}

type createTokenInput struct {
	Body *tokenRequest
}

// tokenRequest is the optional body of a token creation.
type tokenRequest struct {
	MaxUses *int   `json:"max_uses,omitempty" minimum:"1" maximum:"1000" doc:"How many agents may enroll with the token (default 1)"`
	TTL     string `json:"ttl,omitempty" doc:"How long the token is valid, 5m to 720h (default 24h)"`
}

type createTokenOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Token     string    `json:"token" doc:"Shown only in this response"`
		ExpiresAt time.Time `json:"expires_at"`
		HubURL    string    `json:"hub_url" doc:"The hub's public gRPC address for the enrollment command; empty when not configured"`
	}
}

type agentIDInput struct {
	ID string `path:"id"`
}

func (s *server) agentRoutes() {
	route(s, viewer, huma.Operation{
		OperationID: "list-agents", Method: http.MethodGet, Path: "/agents",
		Summary: "Enrolled agents, revoked ones included",
	}, s.listAgents)
	route(s, admin, huma.Operation{
		OperationID: "create-enrollment-token", Method: http.MethodPost, Path: "/agents/tokens", DefaultStatus: http.StatusCreated,
		Summary: "Create an enrollment token",
	}, s.createToken)
	route(s, viewer, huma.Operation{
		OperationID: "get-agent", Method: http.MethodGet, Path: "/agents/{id}",
		Summary: "One agent with its time zone and orphan label problems",
	}, s.getAgent)
	route(s, admin, huma.Operation{
		OperationID: "rename-agent", Method: http.MethodPut, Path: "/agents/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Rename an agent",
	}, s.renameAgent)
	route(s, admin, huma.Operation{
		OperationID: "revoke-agent", Method: http.MethodDelete, Path: "/agents/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Revoke an agent and cut its streams",
	}, s.revokeAgent)
	s.agentRecipientRoutes()
}

func (s *server) listAgents(ctx context.Context, _ *struct{}) (*agentsOutput, error) {
	agents, err := s.d.Enroll.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	out := &agentsOutput{}
	out.Body.Agents = make([]agentView, 0, len(agents))
	for _, a := range agents {
		out.Body.Agents = append(out.Body.Agents, s.agentView(a))
	}
	return out, nil
}

func (s *server) createToken(ctx context.Context, in *createTokenInput) (*createTokenOutput, error) {
	uses, ttl := defaultTokenUses, defaultTokenTTL
	body := in.Body
	if body == nil {
		body = &tokenRequest{}
	}
	if body.MaxUses != nil {
		uses = *body.MaxUses
	}
	if body.TTL != "" {
		d, err := time.ParseDuration(body.TTL)
		if err != nil || d < minTokenTTL || d > maxTokenTTL {
			return nil, huma.Error422UnprocessableEntity("ttl must be a duration from 5m to 720h")
		}
		ttl = d
	}
	now := s.d.Now()
	tok, err := s.d.Enroll.CreateToken(ctx, uses, ttl, actor(ctx))
	if err != nil {
		return nil, err
	}
	tok.CAPin = s.d.CAPin()
	s.audit(ctx, actor(ctx), "token.create", tok.ID.String(), tokenAudit{MaxUses: uses, TTL: ttl.String()})
	out := &createTokenOutput{CacheControl: "no-store"}
	out.Body.Token = enroll.Format(tok)
	out.Body.HubURL = s.d.HubURL
	out.Body.ExpiresAt = now.Add(ttl).UTC()
	return out, nil
}

// tokenAudit is the audit detail of a created token; never the token.
type tokenAudit struct {
	MaxUses int    `json:"max_uses"`
	TTL     string `json:"ttl"`
}

func (s *server) revokeAgent(ctx context.Context, in *agentIDInput) (*struct{}, error) {
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return nil, huma.Error404NotFound("agent not found")
	}
	err = s.d.Enroll.Revoke(ctx, id)
	if errors.Is(err, enroll.ErrUnknownAgent) {
		return nil, huma.Error404NotFound("agent not found")
	}
	if err != nil {
		return nil, err
	}
	s.audit(ctx, actor(ctx), "agent.revoke", id.String(), nil)
	// Config keys apply by name to the one active agent that has it: a
	// revocation can make a name unique again.
	s.pushAsync(ctx, "agent.revoke", s.d.Pusher.PushAll)
	// The revocation stands even if this fails; the rows then go out as
	// usual.
	if n, err := s.d.Notify.DropAgent(ctx, id); err != nil {
		s.log.ErrorContext(ctx, "drop revoked agent's notifications", "agent_id", id.String(), "err", err)
	} else if n > 0 {
		s.log.InfoContext(ctx, "dropped revoked agent's notifications", "agent_id", id.String(), "count", n)
	}
	return nil, nil
}

func (s *server) getAgent(ctx context.Context, in *agentIDInput) (*agentDetailOutput, error) {
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return nil, huma.Error404NotFound("agent not found")
	}
	a, err := s.d.Enroll.GetAgent(ctx, id)
	if errors.Is(err, enroll.ErrUnknownAgent) {
		return nil, huma.Error404NotFound("agent not found")
	}
	if err != nil {
		return nil, err
	}
	orphans, err := s.d.Catalog.Orphans(ctx, id)
	if err != nil {
		return nil, err
	}
	enc, err := s.agentEncryption(ctx, id)
	if err != nil {
		return nil, err
	}
	return &agentDetailOutput{Body: agentDetailView{
		AgentView: s.agentView(a), CreatedAt: a.EnrolledAt, Timezone: a.Timezone, Orphans: problemViews(orphans),
		Encryption: enc,
	}}, nil
}

func (s *server) agentView(a enroll.Agent) agentView {
	return agentView{
		ID: a.ID.String(), Name: a.Name, Version: a.Version, Online: s.d.Registry.Online(a.ID),
		LastSeenAt: a.LastSeenAt, Revoked: a.RevokedAt != nil,
	}
}

// renameAudit is the audit detail of a rename.
type renameAudit struct {
	Name string `json:"name"`
}

func (s *server) renameAgent(ctx context.Context, in *renameAgentInput) (*struct{}, error) {
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return nil, huma.Error404NotFound("agent not found")
	}
	if err := ca.CheckAgentName(in.Body.Name); err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	old, err := s.d.Enroll.GetAgent(ctx, id)
	switch {
	case errors.Is(err, enroll.ErrUnknownAgent):
		return nil, huma.Error404NotFound("agent not found")
	case err != nil:
		return nil, err
	}
	err = s.d.Enroll.RenameAgent(ctx, id, in.Body.Name)
	switch {
	case errors.Is(err, enroll.ErrUnknownAgent):
		return nil, huma.Error404NotFound("agent not found")
	case errors.Is(err, enroll.ErrAgentRevoked):
		return nil, huma.Error409Conflict("agent is revoked and cannot be renamed")
	case err != nil:
		return nil, err
	}
	s.audit(ctx, actor(ctx), "agent.rename", id.String(), renameAudit{Name: in.Body.Name})
	if s.d.AgentKeys != nil {
		s.d.AgentKeys.NameTaken(ctx, id)
		if old.Name != in.Body.Name {
			s.d.AgentKeys.NameVacated(ctx, old.Name)
		}
	}
	// Config keys apply by name: the renamed agent and its old and new
	// namesakes may all change.
	s.pushAsync(ctx, "agent.rename", s.d.Pusher.PushAll)
	return nil, nil
}
