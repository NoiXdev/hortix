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

export type RunFixture = Schemas['RunView'];
export type PolicyFixture = Schemas['PolicyView'];

/** run builds a finished, successful RunView of job `db` on the fixture host. */
export function run(over: Partial<RunFixture> = {}): RunFixture {
  return {
    agent_id: '11111111-1111-4111-8111-111111111111',
    archive_name: 'db-2026-12-09.tar.zst.age',
    finished_at: '2026-12-09T03:00:42Z',
    id: '33333333-3333-4333-8333-333333333333',
    job: 'db',
    received_at: '2026-12-09T03:00:43Z',
    result: null,
    size_bytes: 2048,
    started_at: '2026-12-09T03:00:00Z',
    status: 'ok',
    trigger: 'schedule',
    ...over,
  };
}

/** policy builds an unmanaged PolicyView; override as needed. */
export function policy(over: Partial<PolicyFixture> = {}): PolicyFixture {
  return {
    channel_ids: [],
    config_removed: false,
    default: false,
    id: 'p1',
    managed: false,
    name: 'nightly',
    retention: { keep_daily: 7, keep_last: 0, keep_monthly: 0, keep_weekly: 4 },
    schedule: '0 3 * * *',
    target_ids: ['t1'],
    used_by: [],
    ...over,
  };
}

export type TargetFixture = Schemas['TargetView'];

/** target builds an unmanaged, unused S3 TargetView with both keys set. */
export function target(over: Partial<TargetFixture> = {}): TargetFixture {
  return {
    config_removed: false,
    id: 't1',
    latest_size_bytes: 0,
    managed: false,
    name: 'offsite',
    s3: {
      access_key_set: true,
      bucket: 'backups',
      endpoint: 'https://s3.example.com',
      insecure: false,
      path_style: true,
      prefix: 'hortix/',
      region: 'eu-1',
      secret_key_set: true,
    },
    sftp: null,
    type: 's3',
    used_by: [],
    agent_keys: [],
    ...over,
  };
}

/** sftpTarget builds an unmanaged, unused SFTP TargetView with its key set. */
export function sftpTarget(over: Partial<TargetFixture> = {}): TargetFixture {
  return target({
    id: 't2',
    name: 'nas',
    type: 'sftp',
    s3: null,
    sftp: { host: 'nas.lan', port: 2222, user: 'backup', path: '/srv/hortix', host_key: FINGERPRINT, private_key_set: true },
    ...over,
  });
}

export const FINGERPRINT = 'SHA256:' + 'A'.repeat(43);

export type CredentialFixture = Schemas['CredentialView'];

/** credential builds an unmanaged, unused CredentialView with a password. */
export function credential(over: Partial<CredentialFixture> = {}): CredentialFixture {
  return {
    config_removed: false,
    id: 'pg-main',
    managed: false,
    password_set: true,
    used_by: [],
    user: 'postgres',
    uses: [],
    ...over,
  };
}

export type UserFixture = Schemas['UserView'];

/** user builds an enabled, UI-owned viewer without TOTP. */
export function user(over: Partial<UserFixture> = {}): UserFixture {
  return {
    created_at: '2026-12-01T10:00:00Z',
    disabled: false,
    id: '44444444-4444-4444-8444-444444444444',
    managed: false,
    role: 'viewer',
    totp_enabled: false,
    username: 'bob',
    ...over,
  };
}

export type ChannelFixture = Schemas['ChannelView'];

/** channel builds an unmanaged, unused e-mail ChannelView for every event with
 *  no delivery yet; override as needed (`webhookChannel` for a webhook). */
export function channel(over: Partial<ChannelFixture> = {}): ChannelFixture {
  return {
    config_removed: false,
    email: { from: 'hortix@example.com', host: 'smtp.example.com', password_set: true, port: 587, security: 'starttls', to: ['ops@example.com'], username: 'mailer' },
    events: [],
    id: 'c1',
    language: 'en',
    last_delivery: null,
    managed: false,
    name: 'ops-mail',
    type: 'email',
    used_by: [],
    webhook: null,
    ...over,
  };
}

/** webhookChannel builds an unmanaged, unused webhook ChannelView with its secret set. */
export function webhookChannel(over: Partial<ChannelFixture> = {}): ChannelFixture {
  return channel({
    id: 'c2',
    name: 'pager',
    type: 'webhook',
    email: null,
    webhook: { signing_secret_set: true, url: 'https://hooks.example.com/abc123' },
    ...over,
  });
}

export const RESTORE_ID = '33333333-3333-4333-8333-333333333333';

export function archive(over: Partial<Schemas['ArchiveView']> = {}): Schemas['ArchiveView'] {
  return {
    created_at: '2026-12-09T03:00:00Z',
    has_manifest: true,
    key: 'db/2026-12-09T03-00-00.tar.zst.age',
    kind: 'backup',
    name: '2026-12-09T03-00-00.tar.zst.age',
    run_id: null,
    size_bytes: 3 * 1024 * 1024,
    target_id: 't1',
    target_name: 'offsite',
    verified: true,
    ...over,
  };
}

export function restoreView(over: Partial<Schemas['RestoreView']> = {}): Schemas['RestoreView'] {
  return {
    archive_key: 'db/2026-12-09T03-00-00.tar.zst.age',
    created_at: '2026-12-10T10:00:00Z',
    created_by: 'alice',
    entries: [],
    error: '',
    finished_at: null,
    hub_key_kept: true,
    id: RESTORE_ID,
    job: 'db',
    left_stopped: false,
    plan: null,
    safety_archive_key: '',
    selection: { all: true, paths: [], include_globals: false },
    source_agent_id: '11111111-1111-4111-8111-111111111111',
    started_at: '2026-12-10T10:01:00Z',
    state: 'running',
    steps: [],
    target_agent_id: '11111111-1111-4111-8111-111111111111',
    target_id: 't1',
    ...over,
  };
}
