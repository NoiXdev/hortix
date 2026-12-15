import { infiniteQueryOptions, queryOptions } from '@tanstack/react-query';
import { api, unwrap } from './client.ts';

// Shared read queries. None polls: a page that should refetch every 15 s
// spreads one and adds `refetchInterval: POLL_MS` (lib/queryClient.ts).
// A mutation that changes hosts or jobs invalidates the ['agents'], ['jobs']
// and ['status'] prefixes.

/** GET /agents. */
export const agentsQuery = queryOptions({
  queryKey: ['agents'],
  queryFn: async () => (await unwrap(api.GET('/api/v1/agents'))).agents ?? [],
});

/** GET /agents/tokens: the enrollment tokens, newest first (admin only). */
export const tokensQuery = queryOptions({
  queryKey: ['agents', 'tokens'],
  queryFn: async () => (await unwrap(api.GET('/api/v1/agents/tokens'))).tokens ?? [],
});

/** GET /agents/{id}: one host with its time zone and label problems. */
export const agentQuery = (id: string) =>
  queryOptions({
    queryKey: ['agents', id],
    queryFn: () => unwrap(api.GET('/api/v1/agents/{id}', { params: { path: { id } } })),
  });

/** GET /jobs, or GET /jobs?agent=<id> for one host. */
export const jobsQuery = (agent?: string) =>
  queryOptions({
    queryKey: ['jobs', agent ?? 'all'],
    queryFn: async () => (await unwrap(api.GET('/api/v1/jobs', { params: { query: agent ? { agent } : {} } }))).jobs ?? [],
  });

/** GET /targets. */
export const targetsQuery = queryOptions({
  queryKey: ['targets'],
  queryFn: async () => (await unwrap(api.GET('/api/v1/targets'))).targets ?? [],
});

/** GET /policies. */
export const policiesQuery = queryOptions({
  queryKey: ['policies'],
  queryFn: async () => (await unwrap(api.GET('/api/v1/policies'))).policies ?? [],
});

/** GET /jobs/{agent}/{job}: one job, keyed by the agent id. Under the
 *  ['jobs'] prefix, so job-list invalidations cover it. */
export const jobQuery = (agent: string, job: string) =>
  queryOptions({
    queryKey: ['jobs', agent, job],
    queryFn: () => unwrap(api.GET('/api/v1/jobs/{agent}/{job}', { params: { path: { agent, job } } })),
  });

/** Runs per page of a job's run list. */
export const RUNS_PAGE_SIZE = 50;

/** GET /runs for one job, page by page along `next_cursor` (an empty cursor
 *  ends the list). Key ['runs', agent, job]. */
export const jobRunsQuery = (agent: string, job: string) =>
  infiniteQueryOptions({
    queryKey: ['runs', agent, job],
    initialPageParam: '',
    queryFn: ({ pageParam }) =>
      unwrap(api.GET('/api/v1/runs', { params: { query: { agent, job, limit: RUNS_PAGE_SIZE, ...(pageParam ? { cursor: pageParam } : {}) } } })),
    getNextPageParam: (last) => last.next_cursor || undefined,
  });

/** GET /runs/{id}: one run with its full result. */
export const runQuery = (id: string) =>
  queryOptions({
    queryKey: ['run', id],
    queryFn: () => unwrap(api.GET('/api/v1/runs/{id}', { params: { path: { id } } })),
  });

/** GET /credentials (never with passwords). */
export const credentialsQuery = queryOptions({
  queryKey: ['credentials'],
  queryFn: async () => (await unwrap(api.GET('/api/v1/credentials'))).credentials ?? [],
});

/** GET /encryption/recipients: the public keys archives are encrypted to. */
export const recipientsQuery = queryOptions({
  queryKey: ['recipients'],
  queryFn: async () => (await unwrap(api.GET('/api/v1/encryption/recipients'))).recipients ?? [],
});

/** Audit entries per page. */
export const AUDIT_PAGE_SIZE = 50;

/** GET /audit, newest first, page by page along `next_cursor` (an empty
 *  cursor ends the log). Key ['audit']. */
export const auditQuery = infiniteQueryOptions({
  queryKey: ['audit'],
  initialPageParam: '',
  queryFn: ({ pageParam }) => unwrap(api.GET('/api/v1/audit', { params: { query: { limit: AUDIT_PAGE_SIZE, ...(pageParam ? { cursor: pageParam } : {}) } } })),
  getNextPageParam: (last) => last.next_cursor || undefined,
});

/** GET /users (admins only), config-managed users included. */
export const usersQuery = queryOptions({
  queryKey: ['users'],
  queryFn: async () => (await unwrap(api.GET('/api/v1/users'))).users ?? [],
});

/** GET /notifications. Policies' `used_by` and a channel's `used_by` change
 *  together, so a policy mutation invalidates ['notifications'] too. */
export const channelsQuery = queryOptions({
  queryKey: ['notifications'],
  queryFn: async () => (await unwrap(api.GET('/api/v1/notifications'))).channels ?? [],
});

/** GET /jobs/{agent}/{job}/archives: the archives of a job on every target
 *  (up to 30 s per target), plus the targets that could not be listed. */
export const archivesQuery = (agent: string, job: string) =>
  queryOptions({
    queryKey: ['archives', agent, job],
    queryFn: () => unwrap(api.GET('/api/v1/jobs/{agent}/{job}/archives', { params: { path: { agent, job } } })),
  });

/** GET /restores/{id}: one restore with its steps. */
export const restoreQuery = (id: string) =>
  queryOptions({
    queryKey: ['restore', id],
    queryFn: () => unwrap(api.GET('/api/v1/restores/{id}', { params: { path: { id } } })),
  });

/** GET /restores?agent&job: the restores of a job onto one host, newest first. */
export const restoresQuery = (agent: string, job: string) =>
  queryOptions({
    queryKey: ['restores', agent, job],
    queryFn: async () => (await unwrap(api.GET('/api/v1/restores', { params: { query: { agent, job } } }))).restores ?? [],
  });
