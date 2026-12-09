import type { QueryClient } from '@tanstack/react-query';
import type { RouterHistory } from '@tanstack/react-router';

/**
 * secretPlaces lists every place outside a dialog's own state where
 * `secret` (a one-time value: an enrollment token, the hub private key, a
 * TOTP secret) can be found: the query cache, the mutation cache, local and
 * session storage, the URL and history state, and the document title. A
 * test expects `[]` while the dialog shows the value and after it closed
 * (Review Focus 4), and checks the page text itself.
 */
export function secretPlaces(secret: string, { queryClient, history }: { queryClient: QueryClient; history: RouterHistory }): string[] {
  const has = (value: unknown) => JSON.stringify(value ?? null).includes(secret);
  const places: Record<string, unknown> = {
    'query cache': queryClient
      .getQueryCache()
      .getAll()
      .map((q) => ({ key: q.queryKey, state: q.state })),
    'mutation cache': queryClient
      .getMutationCache()
      .getAll()
      .map((m) => ({ key: m.options.mutationKey, state: m.state })),
    localStorage: { ...localStorage },
    sessionStorage: { ...sessionStorage },
    url: [history.location.href, window.location.href],
    'history state': history.location.state,
    title: document.title,
  };
  return Object.entries(places)
    .filter(([, value]) => has(value))
    .map(([place]) => place);
}

