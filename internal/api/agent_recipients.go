package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/catalog"
)

// agentEncryptionView is what an agent's archives are encrypted to.
type agentEncryptionView struct {
	HubWide []string      `json:"hub_wide" nullable:"false" doc:"The hub's key and encryption.recipients: every host's archives are encrypted to them"`
	Keys    []agentKeyRow `json:"keys" nullable:"false" doc:"The host's own keys: the config file's first (managed), then those set here, in order"`
	Problem string        `json:"problem" doc:"Why the config file's keys apply to no host; empty when they apply"`
}

// agentKeyRow is one of an agent's own keys.
type agentKeyRow struct {
	Recipient string `json:"recipient" doc:"The age recipient"`
	Managed   bool   `json:"managed" doc:"Set by the config file's encryption.agents; cannot be removed here"`
}

type setAgentRecipientsInput struct {
	ID   string `path:"id"`
	Body struct {
		Recipients []string `json:"recipients" doc:"The host's own X25519 age recipients (age1...; post-quantum keys cannot be combined with the hub's key), one per entry, at most 32 of at most 2048 characters each; blank entries are skipped. Replaces the list set here; the config file's keys stay."`
	}
}

// agentRecipientsAudit is the audit detail of a change of an agent's own
// keys: the stored list (public keys, no secrets).
type agentRecipientsAudit struct {
	Recipients []string `json:"recipients"`
}

func (s *server) agentRecipientRoutes() {
	route(s, admin, huma.Operation{
		OperationID: "set-agent-recipients", Method: http.MethodPut, Path: "/agents/{id}/recipients", DefaultStatus: http.StatusNoContent,
		Summary: "Replace a host's own encryption keys; the config file's keys stay",
	}, s.setAgentRecipients)
}

func (s *server) setAgentRecipients(ctx context.Context, in *setAgentRecipientsInput) (*struct{}, error) {
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return nil, huma.Error404NotFound("agent not found")
	}
	stored, err := s.d.Catalog.SetAgentRecipients(ctx, id, in.Body.Recipients)
	if errors.Is(err, catalog.ErrNotFound) {
		return nil, huma.Error404NotFound("agent not found")
	}
	if err != nil {
		return nil, catalogErr(err)
	}
	s.audit(ctx, actor(ctx), "agent.recipients", id.String(), agentRecipientsAudit{Recipients: nonNil(stored)})
	s.pushAgentAsync(ctx, "agent.recipients", id)
	return nil, nil
}

// agentEncryption returns the keys the agent's archives are encrypted to.
func (s *server) agentEncryption(ctx context.Context, id uuid.UUID) (agentEncryptionView, error) {
	hubWide, err := s.d.HubKey.Recipients(ctx)
	if err != nil {
		return agentEncryptionView{}, err
	}
	ar, err := s.d.Catalog.AgentRecipients(ctx, id)
	if err != nil {
		return agentEncryptionView{}, err
	}
	keys := make([]agentKeyRow, 0, len(ar.Config)+len(ar.Own))
	for _, r := range ar.Config {
		keys = append(keys, agentKeyRow{Recipient: r, Managed: true})
	}
	for _, r := range ar.Own {
		keys = append(keys, agentKeyRow{Recipient: r})
	}
	return agentEncryptionView{HubWide: nonNil(hubWide), Keys: keys, Problem: ar.Problem}, nil
}
