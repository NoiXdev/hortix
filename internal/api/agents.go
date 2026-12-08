package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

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
	route(s, admin, huma.Operation{
		OperationID: "revoke-agent", Method: http.MethodDelete, Path: "/agents/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Revoke an agent and cut its streams",
	}, s.revokeAgent)
}

func (s *server) listAgents(ctx context.Context, _ *struct{}) (*agentsOutput, error) {
	agents, err := s.d.Enroll.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	out := &agentsOutput{}
	out.Body.Agents = make([]agentView, 0, len(agents))
	for _, a := range agents {
		out.Body.Agents = append(out.Body.Agents, agentView{
			ID: a.ID.String(), Name: a.Name, Version: a.Version, Online: s.d.Registry.Online(a.ID),
			LastSeenAt: a.LastSeenAt, Revoked: a.RevokedAt != nil,
		})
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
	return nil, nil
}
