package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
)

// credentialView is a database credential; its password is never returned.
type credentialView struct {
	ID            string              `json:"id"`
	User          string              `json:"user"`
	PasswordSet   bool                `json:"password_set"`
	Managed       bool                `json:"managed" doc:"The config file owns the credential; it is read-only here"`
	ConfigRemoved bool                `json:"config_removed" doc:"The config file no longer lists the credential, but a job still uses it"`
	UsedBy        []string            `json:"used_by" doc:"agent/job of each present job that uses the credential"`
	Uses          []credentialUseView `json:"uses" doc:"Every job that names the credential or that an admin released it to; the hub sends it only to allowed, present jobs"`
}

// credentialUseView is one (agent, job) pair of a credential.
type credentialUseView struct {
	AgentID uuid.UUID `json:"agent_id" format:"uuid"`
	Agent   string    `json:"agent" doc:"The agent's name"`
	Job     string    `json:"job"`
	Allowed bool      `json:"allowed" doc:"An admin released the credential to this job"`
	Present bool      `json:"present" doc:"The job is in the agent's latest inventory and names the credential"`
}

type credentialsOutput struct {
	Body struct {
		Credentials []credentialView `json:"credentials"`
	}
}

type createCredentialInput struct {
	Body struct {
		ID       string `json:"id" pattern:"^[a-z0-9][a-z0-9_-]{0,62}$" doc:"The id the hortix.db.credential label names"`
		User     string `json:"user"`
		Password string `json:"password" doc:"Write-only"`
	}
}

type updateCredentialInput struct {
	ID   string `path:"id"`
	Body struct {
		User     string `json:"user"`
		Password string `json:"password,omitempty" doc:"Write-only; omitted or empty keeps the stored password"`
	}
}

type credentialIDInput struct {
	ID string `path:"id"`
}

type credentialBindingInput struct {
	ID   string `path:"id"`
	Body struct {
		AgentID uuid.UUID `json:"agent_id" format:"uuid"`
		Job     string    `json:"job" minLength:"1" doc:"The agent's job the credential is released to"`
	}
}

// credentialBindingAudit is the audit detail of a release change.
type credentialBindingAudit struct {
	ID      string `json:"id"`
	AgentID string `json:"agent_id"`
	Job     string `json:"job"`
}

// credentialAudit is the audit detail of a credential mutation; no password.
type credentialAudit struct {
	ID   string `json:"id"`
	User string `json:"user"`
}

func (s *server) credentialRoutes() {
	route(s, viewer, huma.Operation{
		OperationID: "list-credentials", Method: http.MethodGet, Path: "/credentials",
		Summary: "Every database credential, without passwords",
	}, s.listCredentials)
	route(s, admin, huma.Operation{
		OperationID: "create-credential", Method: http.MethodPost, Path: "/credentials", DefaultStatus: http.StatusCreated,
		Summary: "Create a database credential",
	}, s.createCredential)
	route(s, admin, huma.Operation{
		OperationID: "update-credential", Method: http.MethodPut, Path: "/credentials/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Replace a credential's user and, when given, its password",
	}, s.updateCredential)
	route(s, admin, huma.Operation{
		OperationID: "delete-credential", Method: http.MethodDelete, Path: "/credentials/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Delete a credential that no present job uses",
	}, s.deleteCredential)
	route(s, admin, huma.Operation{
		OperationID: "allow-credential", Method: http.MethodPost, Path: "/credentials/{id}/allow", DefaultStatus: http.StatusNoContent,
		Summary: "Release a credential to one job of one agent",
	}, s.allowCredential)
	route(s, admin, huma.Operation{
		OperationID: "disallow-credential", Method: http.MethodPost, Path: "/credentials/{id}/disallow", DefaultStatus: http.StatusNoContent,
		Summary: "Withdraw a credential's release to one job of one agent",
	}, s.disallowCredential)
}

func (s *server) listCredentials(ctx context.Context, _ *struct{}) (*credentialsOutput, error) {
	cs, err := s.d.Catalog.ListCredentials(ctx)
	if err != nil {
		return nil, err
	}
	used, err := s.d.Catalog.CredentialUsedBy(ctx)
	if err != nil {
		return nil, err
	}
	uses, err := s.d.Catalog.CredentialUses(ctx)
	if err != nil {
		return nil, err
	}
	out := &credentialsOutput{}
	out.Body.Credentials = make([]credentialView, 0, len(cs))
	for _, c := range cs {
		views := make([]credentialUseView, 0, len(uses[c.ID]))
		for _, u := range uses[c.ID] {
			views = append(views, credentialUseView{AgentID: u.AgentID, Agent: u.Agent, Job: u.Job, Allowed: u.Allowed, Present: u.Present})
		}
		out.Body.Credentials = append(out.Body.Credentials, credentialView{
			ID: c.ID, User: c.User, PasswordSet: c.HasPassword, Managed: c.Managed,
			ConfigRemoved: c.ConfigRemoved, UsedBy: nonNil(used[c.ID]), Uses: views,
		})
	}
	return out, nil
}

func (s *server) createCredential(ctx context.Context, in *createCredentialInput) (*createdOutput, error) {
	b := in.Body
	c, err := s.d.Catalog.CreateCredential(ctx, b.ID, b.User, b.Password)
	if err != nil {
		return nil, catalogErr(err)
	}
	s.mutated(ctx, "credential.create", c.ID, credentialAudit{ID: c.ID, User: c.User})
	return newCreated(c.ID), nil
}

func (s *server) updateCredential(ctx context.Context, in *updateCredentialInput) (*struct{}, error) {
	c, err := s.d.Catalog.UpdateCredential(ctx, in.ID, in.Body.User, in.Body.Password)
	if err != nil {
		return nil, catalogErr(err)
	}
	s.mutated(ctx, "credential.update", c.ID, credentialAudit{ID: c.ID, User: c.User})
	return nil, nil
}

func (s *server) deleteCredential(ctx context.Context, in *credentialIDInput) (*struct{}, error) {
	if err := s.d.Catalog.DeleteCredential(ctx, in.ID); err != nil {
		return nil, catalogErr(err)
	}
	s.mutated(ctx, "credential.delete", in.ID, credentialAudit{ID: in.ID})
	return nil, nil
}

func (s *server) allowCredential(ctx context.Context, in *credentialBindingInput) (*struct{}, error) {
	b := in.Body
	if err := s.d.Catalog.AllowCredential(ctx, in.ID, b.AgentID, b.Job); err != nil {
		return nil, catalogErr(err)
	}
	s.bindingChanged(ctx, "credential.allow", in)
	return nil, nil
}

func (s *server) disallowCredential(ctx context.Context, in *credentialBindingInput) (*struct{}, error) {
	b := in.Body
	if err := s.d.Catalog.DisallowCredential(ctx, in.ID, b.AgentID, b.Job); err != nil {
		return nil, catalogErr(err)
	}
	s.bindingChanged(ctx, "credential.disallow", in)
	return nil, nil
}

// bindingChanged audits a release change and pushes the policy of the one
// agent it concerns.
func (s *server) bindingChanged(ctx context.Context, action string, in *credentialBindingInput) {
	s.audit(ctx, actor(ctx), action, in.ID, credentialBindingAudit{ID: in.ID, AgentID: in.Body.AgentID.String(), Job: in.Body.Job})
	s.pushAgentAsync(ctx, action, in.Body.AgentID)
}
