import type { components } from '../api/schema';

type Schemas = components['schemas'];
export type AgentFixture = Schemas['AgentView'];
export type JobFixture = Schemas['JobView'];

/** agent builds an AgentView; override what a test cares about. */
export function agent(over: Partial<AgentFixture> = {}): AgentFixture {
  return {
    id: '11111111-1111-4111-8111-111111111111',
    name: 'web-1',
    version: '1.0.0',
    online: true,
    revoked: false,
    last_seen_at: new Date(Date.now() - 30_000).toISOString(),
    ...over,
  };
}

/** job builds a healthy JobView of `agent`'s host; override as needed. */
export function job(over: Partial<JobFixture> = {}): JobFixture {
  const ago = (ms: number) => new Date(Date.now() - ms).toISOString();
  return {
    agent_id: '11111111-1111-4111-8111-111111111111',
    agent_name: 'web-1',
    name: 'db',
    health: 'ok',
    effective_policy: { id: 'p1', name: 'nightly', schedule: '0 3 * * *', is_default: true },
    first_seen: ago(86_400_000),
    last_seen: ago(60_000),
    last_run: {
      agent_id: '11111111-1111-4111-8111-111111111111',
      archive_name: 'a.tar.zst.age',
      finished_at: ago(3_600_000),
      id: '22222222-2222-4222-8222-222222222222',
      job: 'db',
      received_at: ago(3_600_000),
      result: null,
      size_bytes: 1024,
      started_at: ago(3_700_000),
      status: 'ok',
      trigger: 'schedule',
    },
    last_success_at: ago(3_600_000),
    members: [],
    next_run_at: new Date(Date.now() + 7_200_000).toISOString(),
    policy_id: null,
    present: true,
    problems: [],
    ...over,
  };
}
