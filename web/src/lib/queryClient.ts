import { QueryClient } from '@tanstack/react-query';
import { isApiError } from '../api/problem.ts';

/** The refetch interval of the live pages (overview, host, job):
 *  `useQuery({ ..., refetchInterval: POLL_MS })`. TanStack Query pauses it
 *  while the tab is hidden. */
export const POLL_MS = 15_000;

/**
 * createQueryClient is the app's one query client. Nothing is persisted
 * (no persister): one-time secrets never leave memory. A query is retried
 * once on a network failure or a 5xx, never on a 4xx; a mutation is never
 * retried. A failed refetch keeps the last data, so a page shows it with an
 * ErrorBanner instead of going blank.
 */
export function createQueryClient({ retry = 1 }: { retry?: number } = {}): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: (failures, err) => !(isApiError(err) && err.status < 500) && failures < retry,
        refetchOnWindowFocus: false,
      },
      mutations: { retry: false },
    },
  });
}
