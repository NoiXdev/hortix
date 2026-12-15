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

// tokenView is an enrollment token without its secret.
type tokenView struct {
	ID        string     `json:"id" format:"uuid"`
	MaxUses   int        `json:"max_uses"`
	Uses      int        `json:"uses"`
	ExpiresAt time.Time  `json:"expires_at"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	RevokedAt *time.Time `json:"revoked_at" nullable:"true" doc:"Set once revoked: directly, or by revoking an agent that enrolled with it"`
	Agents    []string   `json:"agents" doc:"The agents that enrolled with the token"`
}

type tokensOutput struct {
	Body struct {
		Tokens []tokenView `json:"tokens"`
	}
}

type tokenIDInput struct {
	ID string `path:"id"`
}

func (s *server) tokenRoutes() {
	route(s, admin, huma.Operation{
		OperationID: "list-enrollment-tokens", Method: http.MethodGet, Path: "/agents/tokens",
		Summary: "Enrollment tokens, newest first, without their secrets",
	}, s.listTokens)
	route(s, admin, huma.Operation{
		OperationID: "revoke-enrollment-token", Method: http.MethodDelete, Path: "/agents/tokens/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Revoke an enrollment token; agents it enrolled stay",
	}, s.revokeToken)
}

func (s *server) listTokens(ctx context.Context, _ *struct{}) (*tokensOutput, error) {
	infos, err := s.d.Enroll.ListTokens(ctx)
	if err != nil {
		return nil, err
	}
	out := &tokensOutput{}
	out.Body.Tokens = make([]tokenView, 0, len(infos))
	for _, ti := range infos {
		v := tokenView{
			ID: ti.ID.String(), MaxUses: ti.MaxUses, Uses: ti.Uses, ExpiresAt: ti.ExpiresAt,
			CreatedBy: ti.CreatedBy, CreatedAt: ti.CreatedAt, RevokedAt: ti.RevokedAt, Agents: make([]string, 0, len(ti.Agents)),
		}
		for _, a := range ti.Agents {
			v.Agents = append(v.Agents, a.String())
		}
		out.Body.Tokens = append(out.Body.Tokens, v)
	}
	return out, nil
}

func (s *server) revokeToken(ctx context.Context, in *tokenIDInput) (*struct{}, error) {
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return nil, huma.Error404NotFound("enrollment token not found")
	}
	if err := s.d.Enroll.RevokeToken(ctx, id); errors.Is(err, enroll.ErrUnknownToken) {
		return nil, huma.Error404NotFound("enrollment token not found")
	} else if err != nil {
		return nil, err
	}
	s.audit(ctx, actor(ctx), "token.revoke", id.String(), nil)
	return &struct{}{}, nil
}
