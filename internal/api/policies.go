package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/retention"
)

// retentionBody is how many archives each retention rule keeps; 0 disables a
// rule. In a create or update an omitted rule is 0.
type retentionBody struct {
	KeepLast    int `json:"keep_last,omitempty"`
	KeepDaily   int `json:"keep_daily,omitempty"`
	KeepWeekly  int `json:"keep_weekly,omitempty"`
	KeepMonthly int `json:"keep_monthly,omitempty"`
}

// retentionView is a policy's retention as the API returns it: every rule is
// present, 0 when it is disabled.
type retentionView struct {
	KeepLast    int `json:"keep_last"`
	KeepDaily   int `json:"keep_daily"`
	KeepWeekly  int `json:"keep_weekly"`
	KeepMonthly int `json:"keep_monthly"`
}

// policyView is a backup policy.
type policyView struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Schedule      string        `json:"schedule" doc:"A cron expression"`
	TargetIDs     []string      `json:"target_ids" doc:"In upload order"`
	ChannelIDs    []string      `json:"channel_ids" doc:"The notification channels the events of the policy's jobs go to, sorted"`
	Retention     retentionView `json:"retention"`
	Default       bool          `json:"default" doc:"Jobs without an assigned policy use the default policy"`
	Managed       bool          `json:"managed" doc:"The config file owns the policy; it is read-only here"`
	ConfigRemoved bool          `json:"config_removed" doc:"The config file no longer lists the policy, but it is still referenced"`
	UsedBy        []string      `json:"used_by" doc:"default and agent/job of each job assigned to the policy"`
}

// policyBody is the body of a policy create or update. The default flag is
// not part of it; it changes through the set-default operation.
type policyBody struct {
	Name       string        `json:"name"`
	Schedule   string        `json:"schedule,omitempty"`
	TargetIDs  []string      `json:"target_ids,omitempty"`
	ChannelIDs []string      `json:"channel_ids,omitempty" doc:"The notification channels the events of the policy's jobs go to. On update an omitted list keeps the current channels and an empty one removes them"`
	Retention  retentionBody `json:"retention,omitempty"`
}

func (b policyBody) policy(id string) catalog.Policy {
	return catalog.Policy{ID: id, Name: b.Name, Schedule: b.Schedule, TargetIDs: b.TargetIDs, ChannelIDs: b.ChannelIDs,
		Retention: retention.Policy{KeepLast: b.Retention.KeepLast, KeepDaily: b.Retention.KeepDaily,
			KeepWeekly: b.Retention.KeepWeekly, KeepMonthly: b.Retention.KeepMonthly}}
}

type policiesOutput struct {
	Body struct {
		Policies []policyView `json:"policies"`
	}
}

type policyOutput struct{ Body policyView }

type policyIDInput struct {
	ID string `path:"id"`
}

type createPolicyInput struct{ Body policyBody }

type updatePolicyInput struct {
	ID   string `path:"id"`
	Body policyBody
}

func (s *server) policyRoutes() {
	route(s, viewer, huma.Operation{
		OperationID: "list-policies", Method: http.MethodGet, Path: "/policies",
		Summary: "Every backup policy",
	}, s.listPolicies)
	route(s, admin, huma.Operation{
		OperationID: "create-policy", Method: http.MethodPost, Path: "/policies", DefaultStatus: http.StatusCreated,
		Summary: "Create a backup policy; the first one becomes the default",
	}, s.createPolicy)
	route(s, viewer, huma.Operation{
		OperationID: "get-policy", Method: http.MethodGet, Path: "/policies/{id}",
		Summary: "One backup policy",
	}, s.getPolicy)
	route(s, admin, huma.Operation{
		OperationID: "update-policy", Method: http.MethodPut, Path: "/policies/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Replace a backup policy",
	}, s.updatePolicy)
	route(s, admin, huma.Operation{
		OperationID: "delete-policy", Method: http.MethodDelete, Path: "/policies/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Delete a policy that is neither the default nor assigned to a job",
	}, s.deletePolicy)
	route(s, admin, huma.Operation{
		OperationID: "duplicate-policy", Method: http.MethodPost, Path: "/policies/{id}/duplicate", DefaultStatus: http.StatusCreated,
		Summary: "Copy a policy, a managed one included, into a new API-owned policy",
	}, s.duplicatePolicy)
	route(s, admin, huma.Operation{
		OperationID: "set-default-policy", Method: http.MethodPost, Path: "/policies/{id}/default", DefaultStatus: http.StatusNoContent,
		Summary: "Make a policy the default, unless the config file claims the default",
	}, s.setDefaultPolicy)
}

func (s *server) listPolicies(ctx context.Context, _ *struct{}) (*policiesOutput, error) {
	ps, err := s.d.Catalog.ListPolicies(ctx)
	if err != nil {
		return nil, err
	}
	used, err := s.d.Catalog.PolicyUsedBy(ctx)
	if err != nil {
		return nil, err
	}
	out := &policiesOutput{}
	out.Body.Policies = make([]policyView, 0, len(ps))
	for _, p := range ps {
		out.Body.Policies = append(out.Body.Policies, newPolicyView(p, used[p.ID]))
	}
	return out, nil
}

func (s *server) getPolicy(ctx context.Context, in *policyIDInput) (*policyOutput, error) {
	p, err := s.d.Catalog.GetPolicy(ctx, in.ID)
	if err != nil {
		return nil, catalogErr(err)
	}
	used, err := s.d.Catalog.PolicyUsedBy(ctx)
	if err != nil {
		return nil, err
	}
	return &policyOutput{Body: newPolicyView(p, used[p.ID])}, nil
}

func (s *server) createPolicy(ctx context.Context, in *createPolicyInput) (*createdOutput, error) {
	p, err := s.d.Catalog.CreatePolicy(ctx, in.Body.policy(""))
	if err != nil {
		return nil, catalogErr(err)
	}
	s.mutated(ctx, "policy.create", p.ID, itemAudit{ID: p.ID, Name: p.Name})
	return newCreated(p.ID), nil
}

func (s *server) updatePolicy(ctx context.Context, in *updatePolicyInput) (*struct{}, error) {
	upd := in.Body.policy(in.ID)
	if in.Body.ChannelIDs == nil {
		// An omitted list keeps the channels, so a client that predates them
		// does not drop a policy's routing.
		cur, err := s.d.Catalog.GetPolicy(ctx, in.ID)
		if err != nil {
			return nil, catalogErr(err)
		}
		upd.ChannelIDs = cur.ChannelIDs
	}
	p, err := s.d.Catalog.UpdatePolicy(ctx, upd)
	if err != nil {
		return nil, catalogErr(err)
	}
	s.mutated(ctx, "policy.update", p.ID, itemAudit{ID: p.ID, Name: p.Name})
	return nil, nil
}

func (s *server) deletePolicy(ctx context.Context, in *policyIDInput) (*struct{}, error) {
	p, err := s.d.Catalog.GetPolicy(ctx, in.ID)
	if err != nil {
		return nil, catalogErr(err)
	}
	if err := s.d.Catalog.DeletePolicy(ctx, in.ID); err != nil {
		return nil, catalogErr(err)
	}
	s.mutated(ctx, "policy.delete", p.ID, itemAudit{ID: p.ID, Name: p.Name})
	return nil, nil
}

func (s *server) duplicatePolicy(ctx context.Context, in *duplicateInput) (*createdOutput, error) {
	p, err := s.d.Catalog.DuplicatePolicy(ctx, in.ID, in.Body.Name)
	if err != nil {
		return nil, catalogErr(err)
	}
	s.mutated(ctx, "policy.duplicate", p.ID, itemAudit{ID: p.ID, Name: p.Name, Source: in.ID})
	return newCreated(p.ID), nil
}

func (s *server) setDefaultPolicy(ctx context.Context, in *policyIDInput) (*struct{}, error) {
	if err := s.d.Catalog.SetDefaultPolicy(ctx, in.ID); err != nil {
		return nil, catalogErr(err)
	}
	p, err := s.d.Catalog.GetPolicy(ctx, in.ID)
	if err != nil {
		return nil, catalogErr(err)
	}
	s.mutated(ctx, "policy.set_default", p.ID, itemAudit{ID: p.ID, Name: p.Name})
	return nil, nil
}

func newPolicyView(p catalog.Policy, usedBy []string) policyView {
	return policyView{
		ID: p.ID, Name: p.Name, Schedule: p.Schedule, TargetIDs: nonNil(p.TargetIDs), ChannelIDs: nonNil(p.ChannelIDs),
		Retention: retentionView{KeepLast: p.Retention.KeepLast, KeepDaily: p.Retention.KeepDaily,
			KeepWeekly: p.Retention.KeepWeekly, KeepMonthly: p.Retention.KeepMonthly},
		Default: p.Default, Managed: p.Managed, ConfigRemoved: p.ConfigRemoved, UsedBy: nonNil(usedBy),
	}
}
