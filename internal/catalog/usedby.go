package catalog

import (
	"context"
	"fmt"
)

// TargetUsedBy returns, for every target a policy uses, the sorted names of
// those policies. Targets without a policy are absent.
func (c *Catalog) TargetUsedBy(ctx context.Context) (map[string][]string, error) {
	out, err := pairs(ctx, c.db,
		`SELECT pt.target_id, p.name FROM policy_targets pt JOIN policies p ON p.id = pt.policy_id`)
	if err != nil {
		return nil, fmt.Errorf("find target references: %w", err)
	}
	return out, nil
}

// PolicyUsedBy returns, for every policy that is referenced, its sorted refs:
// "default" and "<agent name>/<job>" for each job assigned to it.
func (c *Catalog) PolicyUsedBy(ctx context.Context) (map[string][]string, error) {
	out, err := pairs(ctx, c.db,
		`SELECT jp.policy_id, a.name || '/' || jp.job FROM job_policies jp JOIN agents a ON a.id = jp.agent_id
		 UNION ALL
		 SELECT id, 'default' FROM policies WHERE is_default = 1`)
	if err != nil {
		return nil, fmt.Errorf("find policy references: %w", err)
	}
	return out, nil
}

// CredentialUsedBy returns, for every credential a present job uses, the
// sorted "<agent name>/<job>" refs.
func (c *Catalog) CredentialUsedBy(ctx context.Context) (map[string][]string, error) {
	out, err := credentialUsedBy(ctx, c.db)
	if err != nil {
		return nil, fmt.Errorf("find credential references: %w", err)
	}
	return out, nil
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

// pairs runs a query of (key, value) rows and groups the values by key,
// sorted and de-duplicated.
func pairs(ctx context.Context, q querier, query string) (map[string][]string, error) {
	rows, err := q.QueryContext(ctx, query)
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
