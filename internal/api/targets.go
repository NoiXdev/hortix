package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/noixdev/hortix/internal/catalog"
)

// targetView is a storage target; its secrets are never returned.
type targetView struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Type          string   `json:"type"`
	S3            s3View   `json:"s3"`
	Managed       bool     `json:"managed" doc:"The config file owns the target; it is read-only here"`
	ConfigRemoved bool     `json:"config_removed" doc:"The config file no longer lists the target, but a policy still uses it"`
	UsedBy        []string `json:"used_by" doc:"Names of the policies that use the target"`
}

type s3View struct {
	Endpoint     string `json:"endpoint"`
	Region       string `json:"region"`
	Bucket       string `json:"bucket"`
	Prefix       string `json:"prefix"`
	PathStyle    bool   `json:"path_style"`
	Insecure     bool   `json:"insecure"`
	AccessKeySet bool   `json:"access_key_set"`
	SecretKeySet bool   `json:"secret_key_set"`
}

// targetBody is the body of a target create or update. The secrets are
// write-only: on update an omitted or empty one keeps the stored value.
type targetBody struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty" doc:"Only s3 is supported"`
	S3   struct {
		Endpoint  string `json:"endpoint,omitempty"`
		Region    string `json:"region,omitempty"`
		Bucket    string `json:"bucket,omitempty"`
		Prefix    string `json:"prefix,omitempty"`
		PathStyle bool   `json:"path_style,omitempty"`
		Insecure  bool   `json:"insecure,omitempty"`
		AccessKey string `json:"access_key,omitempty" doc:"Write-only"`
		SecretKey string `json:"secret_key,omitempty" doc:"Write-only"`
	} `json:"s3,omitempty"`
}

func (b targetBody) target(id string) catalog.Target {
	return catalog.Target{ID: id, Name: b.Name, Type: b.Type, S3: catalog.S3Settings{
		Endpoint: b.S3.Endpoint, Region: b.S3.Region, Bucket: b.S3.Bucket, Prefix: b.S3.Prefix,
		PathStyle: b.S3.PathStyle, Insecure: b.S3.Insecure, AccessKey: b.S3.AccessKey, SecretKey: b.S3.SecretKey,
	}}
}

type targetsOutput struct {
	Body struct {
		Targets []targetView `json:"targets"`
	}
}

type targetOutput struct{ Body targetView }

type targetIDInput struct {
	ID string `path:"id"`
}

type createTargetInput struct{ Body targetBody }

type updateTargetInput struct {
	ID   string `path:"id"`
	Body targetBody
}

// duplicateInput is shared by the target and policy duplicate operations.
type duplicateInput struct {
	ID   string `path:"id"`
	Body struct {
		Name string `json:"name" minLength:"1"`
	}
}

// createdOutput answers a create or duplicate with the new id.
type createdOutput struct {
	Body struct {
		ID string `json:"id"`
	}
}

func newCreated(id string) *createdOutput {
	out := &createdOutput{}
	out.Body.ID = id
	return out
}

// itemAudit is the audit detail of a target or policy mutation; it holds
// names and ids only.
type itemAudit struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Source string `json:"source,omitempty" doc:"The item a duplicate was copied from"`
}

func (s *server) targetRoutes() {
	route(s, viewer, huma.Operation{
		OperationID: "list-targets", Method: http.MethodGet, Path: "/targets",
		Summary: "Every storage target",
	}, s.listTargets)
	route(s, admin, huma.Operation{
		OperationID: "create-target", Method: http.MethodPost, Path: "/targets", DefaultStatus: http.StatusCreated,
		Summary: "Create a storage target",
	}, s.createTarget)
	route(s, viewer, huma.Operation{
		OperationID: "get-target", Method: http.MethodGet, Path: "/targets/{id}",
		Summary: "One storage target",
	}, s.getTarget)
	route(s, admin, huma.Operation{
		OperationID: "update-target", Method: http.MethodPut, Path: "/targets/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Replace a storage target; an omitted or empty secret keeps the stored one",
	}, s.updateTarget)
	route(s, admin, huma.Operation{
		OperationID: "delete-target", Method: http.MethodDelete, Path: "/targets/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Delete a storage target that no policy uses",
	}, s.deleteTarget)
	route(s, admin, huma.Operation{
		OperationID: "duplicate-target", Method: http.MethodPost, Path: "/targets/{id}/duplicate", DefaultStatus: http.StatusCreated,
		Summary: "Copy a target, a managed one included, into a new API-owned target",
	}, s.duplicateTarget)
}

func (s *server) listTargets(ctx context.Context, _ *struct{}) (*targetsOutput, error) {
	ts, err := s.d.Catalog.ListTargets(ctx)
	if err != nil {
		return nil, err
	}
	used, err := s.d.Catalog.TargetUsedBy(ctx)
	if err != nil {
		return nil, err
	}
	out := &targetsOutput{}
	out.Body.Targets = make([]targetView, 0, len(ts))
	for _, t := range ts {
		out.Body.Targets = append(out.Body.Targets, newTargetView(t, used[t.ID]))
	}
	return out, nil
}

func (s *server) getTarget(ctx context.Context, in *targetIDInput) (*targetOutput, error) {
	t, err := s.d.Catalog.GetTarget(ctx, in.ID)
	if err != nil {
		return nil, catalogErr(err)
	}
	used, err := s.d.Catalog.TargetUsedBy(ctx)
	if err != nil {
		return nil, err
	}
	return &targetOutput{Body: newTargetView(t, used[t.ID])}, nil
}

func (s *server) createTarget(ctx context.Context, in *createTargetInput) (*createdOutput, error) {
	t, err := s.d.Catalog.CreateTarget(ctx, in.Body.target(""))
	if err != nil {
		return nil, catalogErr(err)
	}
	s.mutated(ctx, "target.create", t.ID, itemAudit{ID: t.ID, Name: t.Name})
	return newCreated(t.ID), nil
}

func (s *server) updateTarget(ctx context.Context, in *updateTargetInput) (*struct{}, error) {
	t, err := s.d.Catalog.UpdateTarget(ctx, in.Body.target(in.ID))
	if err != nil {
		return nil, catalogErr(err)
	}
	s.mutated(ctx, "target.update", t.ID, itemAudit{ID: t.ID, Name: t.Name})
	return nil, nil
}

func (s *server) deleteTarget(ctx context.Context, in *targetIDInput) (*struct{}, error) {
	t, err := s.d.Catalog.GetTarget(ctx, in.ID)
	if err != nil {
		return nil, catalogErr(err)
	}
	if err := s.d.Catalog.DeleteTarget(ctx, in.ID); err != nil {
		return nil, catalogErr(err)
	}
	s.mutated(ctx, "target.delete", t.ID, itemAudit{ID: t.ID, Name: t.Name})
	return nil, nil
}

func (s *server) duplicateTarget(ctx context.Context, in *duplicateInput) (*createdOutput, error) {
	t, err := s.d.Catalog.DuplicateTarget(ctx, in.ID, in.Body.Name)
	if err != nil {
		return nil, catalogErr(err)
	}
	s.mutated(ctx, "target.duplicate", t.ID, itemAudit{ID: t.ID, Name: t.Name, Source: in.ID})
	return newCreated(t.ID), nil
}

func newTargetView(t catalog.Target, usedBy []string) targetView {
	return targetView{
		ID: t.ID, Name: t.Name, Type: t.Type, Managed: t.Managed, ConfigRemoved: t.ConfigRemoved, UsedBy: nonNil(usedBy),
		S3: s3View{
			Endpoint: t.S3.Endpoint, Region: t.S3.Region, Bucket: t.S3.Bucket, Prefix: t.S3.Prefix,
			PathStyle: t.S3.PathStyle, Insecure: t.S3.Insecure,
			AccessKeySet: t.HasAccessKey, SecretKeySet: t.HasSecretKey,
		},
	}
}
