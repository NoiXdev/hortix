package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/runs"
)

// targetView is a storage target; its secrets are never returned. Only the
// settings block that matches type is set; the other one is null.
type targetView struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Type          string         `json:"type" doc:"s3 or sftp"`
	S3            *s3View        `json:"s3" doc:"The S3 settings; null unless type is s3"`
	SFTP          *sftpView      `json:"sftp" doc:"The SFTP settings; null unless type is sftp"`
	Managed       bool           `json:"managed" doc:"The config file owns the target; it is read-only here"`
	ConfigRemoved bool           `json:"config_removed" doc:"The config file no longer lists the target, but a policy still uses it"`
	UsedBy        []string       `json:"used_by" doc:"Names of the policies that use the target"`
	AgentKeys     []agentKeyView `json:"agent_keys" doc:"Agents with their own login for the target; they get it in place of the shared one"`
	LatestSize    int64          `json:"latest_size_bytes" doc:"The size of the latest backups on the target: per present job of a non-revoked agent, the size of its newest run that uploaded to the target, summed. Only the newest 50 ok or partial runs of each job are considered"`
}

// s3View is the S3 settings of a target; the target view's field is null for
// another type.
type s3View struct {
	_            struct{} `nullable:"true"`
	Endpoint     string   `json:"endpoint"`
	Region       string   `json:"region"`
	Bucket       string   `json:"bucket"`
	Prefix       string   `json:"prefix"`
	PathStyle    bool     `json:"path_style"`
	Insecure     bool     `json:"insecure"`
	AccessKeySet bool     `json:"access_key_set"`
	SecretKeySet bool     `json:"secret_key_set"`
}

// sftpView is the SFTP settings of a target; the target view's field is null
// for another type.
type sftpView struct {
	_             struct{} `nullable:"true"`
	Host          string   `json:"host"`
	Port          int      `json:"port" doc:"0 means 22"`
	User          string   `json:"user"`
	Path          string   `json:"path"`
	HostKey       string   `json:"host_key" doc:"The SHA256 fingerprint of one of the server's host keys"`
	PrivateKeySet bool     `json:"private_key_set"`
}

// targetBody is the body of a target create or update. Only the settings
// block that matches type is used. The secrets are write-only: on update an
// omitted or empty one keeps the stored value.
type targetBody struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty" doc:"s3 or sftp; it cannot change on update, where an omitted type keeps the current one"`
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
	SFTP struct {
		Host       string `json:"host,omitempty"`
		Port       int    `json:"port,omitempty" doc:"0 or omitted means 22"`
		User       string `json:"user,omitempty"`
		Path       string `json:"path,omitempty" doc:"The directory archives are stored under"`
		HostKey    string `json:"host_key,omitempty" doc:"The SHA256 fingerprint of one of the server's host keys, as ssh-keygen -lf prints it (SHA256:...)"`
		PrivateKey string `json:"private_key,omitempty" doc:"Write-only; an unencrypted OpenSSH or PEM private key"`
	} `json:"sftp,omitempty"`
}

func (b targetBody) target(id string) catalog.Target {
	return catalog.Target{ID: id, Name: b.Name, Type: b.Type,
		S3: catalog.S3Settings{
			Endpoint: b.S3.Endpoint, Region: b.S3.Region, Bucket: b.S3.Bucket, Prefix: b.S3.Prefix,
			PathStyle: b.S3.PathStyle, Insecure: b.S3.Insecure, AccessKey: b.S3.AccessKey, SecretKey: b.S3.SecretKey,
		},
		SFTP: catalog.SFTPSettings{
			Host: b.SFTP.Host, Port: b.SFTP.Port, User: b.SFTP.User, Path: b.SFTP.Path,
			HostKey: b.SFTP.HostKey, PrivateKey: b.SFTP.PrivateKey,
		},
	}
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
	s.agentKeyRoutes()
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
	ids := make([]string, 0, len(ts))
	for _, t := range ts {
		ids = append(ids, t.ID)
	}
	sizes, err := s.latestSizes(ctx, ids)
	if err != nil {
		return nil, err
	}
	keys, err := s.d.Catalog.AllTargetAgentKeys(ctx)
	if err != nil {
		return nil, err
	}
	out := &targetsOutput{}
	out.Body.Targets = make([]targetView, 0, len(ts))
	for _, t := range ts {
		out.Body.Targets = append(out.Body.Targets, newTargetView(t, used[t.ID], sizes[t.ID], keys[t.ID]))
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
	sizes, err := s.latestSizes(ctx, []string{t.ID})
	if err != nil {
		return nil, err
	}
	keys, err := s.d.Catalog.TargetAgentKeys(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	return &targetOutput{Body: newTargetView(t, used[t.ID], sizes[t.ID], keys)}, nil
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

// latestSizes returns the latest_size_bytes of every target id: it counts
// the present jobs of non-revoked agents.
func (s *server) latestSizes(ctx context.Context, targetIDs []string) (map[string]int64, error) {
	jobs, err := s.d.Catalog.ListJobs(ctx)
	if err != nil {
		return nil, err
	}
	var keys []runs.JobKey
	for _, j := range jobs {
		if j.Present && !j.AgentRevoked {
			keys = append(keys, runs.JobKey{AgentID: j.AgentID, Job: j.Name})
		}
	}
	return s.d.Runs.LatestUploadSizes(ctx, keys, targetIDs)
}

func newTargetView(t catalog.Target, usedBy []string, latestSize int64, keys []catalog.AgentKeyInfo) targetView {
	v := targetView{
		ID: t.ID, Name: t.Name, Type: t.Type, Managed: t.Managed, ConfigRemoved: t.ConfigRemoved, UsedBy: nonNil(usedBy),
		LatestSize: latestSize, AgentKeys: agentKeyViews(keys),
	}
	switch t.Type {
	case config.TypeS3:
		v.S3 = &s3View{
			Endpoint: t.S3.Endpoint, Region: t.S3.Region, Bucket: t.S3.Bucket, Prefix: t.S3.Prefix,
			PathStyle: t.S3.PathStyle, Insecure: t.S3.Insecure,
			AccessKeySet: t.HasAccessKey, SecretKeySet: t.HasSecretKey,
		}
	case config.TypeSFTP:
		v.SFTP = &sftpView{
			Host: t.SFTP.Host, Port: t.SFTP.Port, User: t.SFTP.User, Path: t.SFTP.Path, HostKey: t.SFTP.HostKey,
			PrivateKeySet: t.HasPrivateKey,
		}
	}
	return v
}
