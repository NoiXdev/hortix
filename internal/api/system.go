package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/noixdev/hortix/internal/hubkey"
)

type statusOutput struct {
	Body struct {
		Version      string `json:"version"`
		AgentsOnline int    `json:"agents_online"`
		AgentsTotal  int    `json:"agents_total" doc:"Enrolled agents that are not revoked"`
	}
}

type recipientsOutput struct {
	Body struct {
		Recipients []string `json:"recipients" doc:"Every age recipient archives are encrypted to"`
	}
}

type revealOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Identity string `json:"identity" doc:"The hub's age private key; shown only once"`
	}
}

type reloadOutput struct {
	Body struct {
		Warnings []string `json:"warnings"`
	}
}

type auditInput struct {
	Limit  int    `query:"limit" minimum:"1" maximum:"500" default:"50"`
	Before string `query:"before" doc:"Only entries older than this RFC 3339 instant"`
}

type auditEntry struct {
	ID     int64           `json:"id"`
	At     time.Time       `json:"at"`
	Actor  string          `json:"actor"`
	Action string          `json:"action"`
	Object string          `json:"object"`
	Detail json.RawMessage `json:"detail"`
}

type auditOutput struct {
	Body struct {
		Entries []auditEntry `json:"entries"`
	}
}

func (s *server) systemRoutes() {
	route(s, public, huma.Operation{
		OperationID: "get-status", Method: http.MethodGet, Path: "/status",
		Summary: "Hub version and agent counts",
	}, s.status)
	route(s, viewer, huma.Operation{
		OperationID: "list-recipients", Method: http.MethodGet, Path: "/encryption/recipients",
		Summary: "The age recipients archives are encrypted to",
	}, s.recipients)
	route(s, admin, huma.Operation{
		OperationID: "reveal-hub-key", Method: http.MethodPost, Path: "/encryption/reveal",
		Summary: "Show the hub's private key, once",
	}, s.reveal)
	route(s, admin, huma.Operation{
		OperationID: "reload-config", Method: http.MethodPost, Path: "/config/reload",
		Summary: "Reload the config file",
	}, s.reload)
	route(s, admin, huma.Operation{
		OperationID: "list-audit", Method: http.MethodGet, Path: "/audit",
		Summary: "The audit log, newest first",
	}, s.listAudit)
}

func (s *server) status(ctx context.Context, _ *struct{}) (*statusOutput, error) {
	agents, err := s.d.Enroll.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	out := &statusOutput{}
	out.Body.Version = s.d.Version
	for _, a := range agents {
		if a.RevokedAt != nil {
			continue
		}
		out.Body.AgentsTotal++
		if s.d.Registry.Online(a.ID) {
			out.Body.AgentsOnline++
		}
	}
	return out, nil
}

func (s *server) recipients(ctx context.Context, _ *struct{}) (*recipientsOutput, error) {
	rs, err := s.d.HubKey.Recipients(ctx)
	if err != nil {
		return nil, err
	}
	out := &recipientsOutput{}
	out.Body.Recipients = nonNil(rs)
	return out, nil
}

func (s *server) reveal(ctx context.Context, _ *struct{}) (*revealOutput, error) {
	id, err := s.d.HubKey.RevealOnce(ctx)
	switch {
	case errors.Is(err, hubkey.ErrAlreadyShown):
		return nil, huma.Error410Gone("hub private key was already shown")
	case errors.Is(err, hubkey.ErrNotKept):
		return nil, huma.Error410Gone("hub private key is not kept")
	case err != nil:
		return nil, err
	}
	s.audit(ctx, actor(ctx), "encryption.reveal", "hub-key", nil)
	out := &revealOutput{CacheControl: "no-store"}
	out.Body.Identity = id
	return out, nil
}

func (s *server) reload(ctx context.Context, _ *struct{}) (*reloadOutput, error) {
	warnings, err := s.d.Reload(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "config reload failed", "err", err)
		return nil, huma.Error422UnprocessableEntity("config reload failed", lineErrors(err.Error())...)
	}
	s.audit(ctx, actor(ctx), "config.reload", "config", reloadAudit{Warnings: len(warnings)})
	out := &reloadOutput{}
	out.Body.Warnings = nonNil(warnings)
	return out, nil
}

// reloadAudit is the audit detail of a reload.
type reloadAudit struct {
	Warnings int `json:"warnings"`
}

func (s *server) listAudit(ctx context.Context, in *auditInput) (*auditOutput, error) {
	var before time.Time
	if in.Before != "" {
		t, err := time.Parse(time.RFC3339, in.Before)
		if err != nil {
			return nil, huma.Error422UnprocessableEntity("before must be an RFC 3339 instant")
		}
		before = t
	}
	entries, err := s.d.Auth.ListAudit(ctx, in.Limit, before)
	if err != nil {
		return nil, err
	}
	out := &auditOutput{}
	out.Body.Entries = make([]auditEntry, 0, len(entries))
	for _, e := range entries {
		out.Body.Entries = append(out.Body.Entries, auditEntry{
			ID: e.ID, At: e.At, Actor: e.Actor, Action: e.Action, Object: e.Object, Detail: e.Detail,
		})
	}
	return out, nil
}
