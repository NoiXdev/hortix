import { queryOptions } from '@tanstack/react-query';
import { api, unwrap } from '../api/client.ts';

/** GET /status: the hub version and the agent counts. */
export const statusQuery = queryOptions({
  queryKey: ['status'],
  queryFn: () => unwrap(api.GET('/api/v1/status')),
});
