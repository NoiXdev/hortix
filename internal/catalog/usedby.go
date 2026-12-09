package catalog

import (
	"context"
	"fmt"
)

// The reference rules, each in one place. A query yields (id, ref) rows: the
// id of the referenced item and a ref naming its user. The batch helpers
// (*UsedBy) group all rows; the per-id helpers (*Refs, used by delete and
// Reconcile) filter the same query. Jobs and assignments of revoked agents
// reference nothing: a revoked host never runs a job again, so it must not
// pin a credential or policy forever.
const (
	// A target is used by every policy that lists it.
	targetRefsQuery = `SELECT pt.target_id AS id, p.name AS ref
		 FROM policy_targets pt JOIN policies p ON p.id = pt.policy_id`
	// A notification channel is used by every policy that routes to it.
	channelRefsQuery = `SELECT pc.channel_id AS id, p.name AS ref
		 FROM policy_channels pc JOIN policies p ON p.id = pc.policy_id`
	// A policy is used as the default and by every job assigned to it.
	policyRefsQuery = `SELECT jp.policy_id AS id, a.name || '/' || jp.job AS ref
		 FROM job_policies jp JOIN agents a ON a.id = jp.agent_id
		 WHERE a.revoked_at IS NULL
		 UNION ALL
		 SELECT id, 'default' FROM policies WHERE is_default = 1`
)

// releaseRevokedAssignments drops a policy's assignments to jobs of revoked
// agents. They are no references, but the foreign key would stop the delete.
const releaseRevokedAssignments = `DELETE FROM job_policies WHERE policy_id = ?
	 AND agent_id IN (SELECT id FROM agents WHERE revoked_at IS NOT NULL)`

// TargetUsedBy returns, for every target a policy uses, the sorted names of
// those policies. Targets without a policy are absent.
func (c *Catalog) TargetUsedBy(ctx context.Context) (map[string][]string, error) {
	out, err := pairs(ctx, c.db, targetRefsQuery)
	if err != nil {
		return nil, fmt.Errorf("find target references: %w", err)
	}
	return out, nil
}

// targetRefs returns the sorted names of the policies that use the target.
func targetRefs(ctx context.Context, q querier, id string) ([]string, error) {
	out, err := refsOf(ctx, q, targetRefsQuery, id)
	if err != nil {
		return nil, fmt.Errorf("find target references: %w", err)
	}
	return out, nil
}

// ChannelUsedBy returns, for every notification channel a policy routes to,
// the sorted names of those policies. Channels without a policy are absent.
func (c *Catalog) ChannelUsedBy(ctx context.Context) (map[string][]string, error) {
	out, err := pairs(ctx, c.db, channelRefsQuery)
	if err != nil {
		return nil, fmt.Errorf("find channel references: %w", err)
	}
	return out, nil
}

// channelRefs returns the sorted names of the policies that route to the
// channel.
func channelRefs(ctx context.Context, q querier, id string) ([]string, error) {
	out, err := refsOf(ctx, q, channelRefsQuery, id)
	if err != nil {
		return nil, fmt.Errorf("find channel references: %w", err)
	}
	return out, nil
}

// PolicyUsedBy returns, for every policy that is referenced, its sorted refs:
// "default" and "<agent name>/<job>" for each job assigned to it.
func (c *Catalog) PolicyUsedBy(ctx context.Context) (map[string][]string, error) {
	out, err := pairs(ctx, c.db, policyRefsQuery)
	if err != nil {
		return nil, fmt.Errorf("find policy references: %w", err)
	}
	return out, nil
}

// policyRefs returns "default" when the policy is the default plus
// "<agent name>/<job>" for each job assigned to it, sorted.
func policyRefs(ctx context.Context, q querier, id string) ([]string, error) {
	out, err := refsOf(ctx, q, policyRefsQuery, id)
	if err != nil {
		return nil, fmt.Errorf("find policy references: %w", err)
	}
	return out, nil
}

// CredentialUsedBy returns, for every credential a present job of an active
// agent uses, the sorted "<agent name>/<job>" refs.
func (c *Catalog) CredentialUsedBy(ctx context.Context) (map[string][]string, error) {
	out, err := credentialUsedBy(ctx, c.db)
	if err != nil {
		return nil, fmt.Errorf("find credential references: %w", err)
	}
	return out, nil
}

// credentialRefs returns "<agent name>/<job>" for each present job with a
// member that uses the credential. Credential references live in the stored
// inventories, so the rule is credentialUsedBy's.
func credentialRefs(ctx context.Context, q querier, id string) ([]string, error) {
	all, err := credentialUsedBy(ctx, q)
	return all[id], err
}

func credentialUsedBy(ctx context.Context, q querier) (map[string][]string, error) {
	jobs, err := presentJobs(ctx, q, "")
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, j := range jobs {
		for _, m := range j.inv.GetMembers() {
			if id := m.GetCredential(); id != "" {
				out[id] = append(out[id], j.agentName+"/"+j.inv.GetName())
			}
		}
	}
	for id, refs := range out {
		out[id] = sortedRefs(refs)
	}
	return out, nil
}

// refsOf returns the refs of one id from a reference query.
func refsOf(ctx context.Context, q querier, query, id string) ([]string, error) {
	out, err := pairs(ctx, q, `SELECT id, ref FROM (`+query+`) WHERE id = ?`, id)
	return out[id], err
}

// pairs runs a query of (key, value) rows and groups the values by key,
// sorted and de-duplicated.
func pairs(ctx context.Context, q querier, query string, args ...any) (map[string][]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		out[k] = append(out[k], v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	for k, vs := range out {
		out[k] = sortedRefs(vs)
	}
	return out, nil
}
