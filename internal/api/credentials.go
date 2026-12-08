package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// credentialView is a database credential; its password is never returned.
type credentialView struct {
	ID            string   `json:"id"`
	User          string   `json:"user"`
	PasswordSet   bool     `json:"password_set"`
	Managed       bool     `json:"managed" doc:"The config file owns the credential; it is read-only here"`
	ConfigRemoved bool     `json:"config_removed" doc:"The config file no longer lists the credential, but a job still uses it"`
	UsedBy        []string `json:"used_by" doc:"agent/job of each present job that uses the credential"`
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
	out := &credentialsOutput{}
	out.Body.Credentials = make([]credentialView, 0, len(cs))
	for _, c := range cs {
		out.Body.Credentials = append(out.Body.Credentials, credentialView{
			ID: c.ID, User: c.User, PasswordSet: c.HasPassword, Managed: c.Managed,
			ConfigRemoved: c.ConfigRemoved, UsedBy: nonNil(used[c.ID]),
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
