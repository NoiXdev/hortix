import { queryOptions } from '@tanstack/react-query';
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
