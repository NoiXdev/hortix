package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/policyrev"
)

// Effective builds the policy the hub pushes to one agent:
//
//   - the default policy and every policy assigned to one of the agent's jobs
//   - the targets those policies use
//   - the credentials referenced by the agent's present jobs (its latest
//     inventory) that an admin released to those jobs; unknown credential
//     ids are skipped
//
// Assignments holds only explicit assignments (job -> policy id); other jobs
// use DefaultPolicyId. Repeated fields are sorted by id, a policy's target ids
// keep their order, and timezone passes through unchanged. Recipients are the
// given ones followed by the agent's own (AgentRecipients: config, then web
// interface), duplicates removed with the first one kept; an agent without
// keys of its own gets the given list unchanged.
// Secrets are in plain text: the result must only travel over the agent's
// mTLS stream and never be logged. Revision is policyrev.Revision, the same
// one a standalone agent computes.
func (c *Catalog) Effective(ctx context.Context, agentID uuid.UUID, recipients []string, timezone string) (*agentpb.EffectivePolicy, error) {
	ep := &agentpb.EffectivePolicy{Recipients: recipients, Timezone: timezone}
	if err := c.tx(ctx, func(tx *sql.Tx) error {
		return c.fillEffective(ctx, tx, agentID.String(), ep)
	}); err != nil {
		return nil, fmt.Errorf("build effective policy: %w", err)
	}
	rev, err := policyrev.Revision(ep)
	if err != nil {
		return nil, fmt.Errorf("compute policy revision: %w", err)
	}
	ep.Revision = rev
	return ep, nil
}

func (c *Catalog) fillEffective(ctx context.Context, tx *sql.Tx, agentID string, ep *agentpb.EffectivePolicy) error {
	ar, err := agentRecipients(ctx, tx, agentID)
	switch {
	case errors.Is(err, ErrNotFound): // an unknown agent has no keys of its own
	case err != nil:
		return err
	default:
		ep.Recipients = withAgentRecipients(ep.Recipients, ar)
	}
	policyIDs := map[string]bool{}
	defaults, err := queryStrings(ctx, tx, `SELECT id FROM policies WHERE is_default = 1`)
	if err != nil {
		return fmt.Errorf("read default policy: %w", err)
	}
	if len(defaults) == 1 {
		ep.DefaultPolicyId = defaults[0]
		policyIDs[defaults[0]] = true
	}
	if err := assignments(ctx, tx, agentID, ep, policyIDs); err != nil {
		return err
	}

	targetIDs := map[string]bool{}
	for _, id := range sortedKeys(policyIDs) {
		p, err := getPolicy(ctx, tx, id)
		if err != nil {
			return fmt.Errorf("read policy: %w", err)
		}
		r := p.Retention
		ep.Policies = append(ep.Policies, &agentpb.PolicySpec{
			Id: p.ID, Name: p.Name, Schedule: p.Schedule, TargetIds: p.TargetIDs,
			KeepLast: count32(r.KeepLast), KeepDaily: count32(r.KeepDaily),
			KeepWeekly: count32(r.KeepWeekly), KeepMonthly: count32(r.KeepMonthly),
		})
		for _, t := range p.TargetIDs {
			targetIDs[t] = true
		}
	}
	for _, id := range sortedKeys(targetIDs) {
		spec, err := c.agentTargetSpec(ctx, tx, id, agentID)
		if err != nil {
			return err
		}
		ep.Targets = append(ep.Targets, spec)
	}
	return c.credentialSpecs(ctx, tx, agentID, ep)
}

func assignments(ctx context.Context, tx *sql.Tx, agentID string, ep *agentpb.EffectivePolicy, policyIDs map[string]bool) error {
	rows, err := tx.QueryContext(ctx, `SELECT job, policy_id FROM job_policies WHERE agent_id = ?`, agentID)
	if err != nil {
		return fmt.Errorf("read assignments: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var job, policy string
		if err := rows.Scan(&job, &policy); err != nil {
			return fmt.Errorf("scan assignment: %w", err)
		}
		if ep.Assignments == nil {
			ep.Assignments = map[string]string{}
		}
		ep.Assignments[job] = policy
		policyIDs[policy] = true
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read assignments: %w", err)
	}
	return nil
}

// TargetSpec returns the stored target id as a spec with its shared secrets,
// read in its own transaction; ErrNotFound if it does not exist. It is the
// hub's own login: a spec for an agent comes from AgentTargetSpec.
func (c *Catalog) TargetSpec(ctx context.Context, id string) (*agentpb.TargetSpec, error) {
	var spec *agentpb.TargetSpec
	err := c.tx(ctx, func(tx *sql.Tx) (err error) {
		spec, err = c.targetSpec(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return spec, nil
}

func (c *Catalog) targetSpec(ctx context.Context, tx *sql.Tx, id string) (*agentpb.TargetSpec, error) {
	t, err := getTarget(ctx, tx, id)
	if err != nil {
		return nil, fmt.Errorf("read target: %w", err)
	}
	if t, err = c.withSecrets(ctx, tx, t); err != nil {
		return nil, err
	}
	spec := &agentpb.TargetSpec{Id: t.ID, Name: t.Name, Type: t.Type}
	switch t.Type {
	case config.TypeS3:
		spec.S3 = &agentpb.S3Spec{Endpoint: t.S3.Endpoint, Region: t.S3.Region, Bucket: t.S3.Bucket, Prefix: t.S3.Prefix,
			PathStyle: t.S3.PathStyle, Insecure: t.S3.Insecure, AccessKey: t.S3.AccessKey, SecretKey: t.S3.SecretKey}
	case config.TypeSFTP:
		spec.Sftp = &agentpb.SFTPSpec{Host: t.SFTP.Host, Port: count32(t.SFTP.Port), User: t.SFTP.User,
			Path: t.SFTP.Path, PrivateKey: t.SFTP.PrivateKey, HostKey: t.SFTP.HostKey}
	}
	return spec, nil
}

// credentialSpecs adds the credentials the agent's present jobs name, each
// only for the jobs an admin released it to (credential_bindings). A
// credential no allowed job names is left out, so a label alone never
// fetches a secret; the spec's jobs let the agent refuse it for other jobs.
func (c *Catalog) credentialSpecs(ctx context.Context, tx *sql.Tx, agentID string, ep *agentpb.EffectivePolicy) error {
	jobs, err := presentJobs(ctx, tx, agentID)
	if err != nil {
		return err
	}
	allowed, err := allowedJobs(ctx, tx, agentID)
	if err != nil {
		return err
	}
	released := map[string]map[string]bool{} // credential id -> jobs
	for _, j := range jobs {
		for _, m := range j.inv.GetMembers() {
			id, name := m.GetCredential(), j.inv.GetName()
			if id == "" || !allowed[id][name] {
				continue
			}
			if released[id] == nil {
				released[id] = map[string]bool{}
			}
			released[id][name] = true
		}
	}
	for _, id := range sortedKeys(released) {
		cr, err := getCredential(ctx, tx, id)
		if errors.Is(err, ErrNotFound) {
			continue // unknown ids are skipped
		}
		if err != nil {
			return fmt.Errorf("read credential: %w", err)
		}
		sealed, err := sealedPassword(ctx, tx, id)
		if err != nil {
			return err
		}
		pw, err := c.open(sealed, aadCredential(id))
		if err != nil {
			return err
		}
		ep.Credentials = append(ep.Credentials, &agentpb.CredentialSpec{
			Id: cr.ID, User: cr.User, Password: pw, Jobs: sortedKeys(released[id]),
		})
	}
	return nil
}

// count32 converts a validated, non-negative retention count or port,
// saturating at the proto field's range.
func count32(n int) int32 {
	if n > math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(n) //nolint:gosec // bounded above; config validation rejects negatives
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
