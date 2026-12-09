import { act, render } from '@testing-library/react';
import { createMemoryHistory } from '@tanstack/react-router';
import { App } from '../App.tsx';
import { createAppRouter, type AppRouter } from '../router.tsx';
import { createQueryClient } from '../lib/queryClient.ts';
import type { Lang } from '../i18n/types.ts';

/**
 * renderApp renders the whole app (providers, router, guards) at `path`
 * with a fresh query client and an in-memory history. Mock the API with
 * mockApi first. The language is fixed (`en` unless given), so assertions
 * do not depend on the test machine's browser language.
 */
export function renderApp(path: string, { lang = 'en' }: { lang?: Lang } = {}) {
  return renderAppWith(path, () => {}, { lang });
}

/** renderAppWith is renderApp with a hook to change the router before the
 *  first render (e.g. swap a route's component). */
export function renderAppWith(path: string, adjust: (router: AppRouter) => void, { lang = 'en' }: { lang?: Lang } = {}) {
  const queryClient = createQueryClient({ retry: 0 });
  const history = createMemoryHistory({ initialEntries: [path] });
  const router = createAppRouter({ queryClient, history });
  adjust(router);
  const utils = render(<App router={router} queryClient={queryClient} lang={lang} />);
  return { ...utils, router, queryClient, history };
}

/** tryLeave starts a navigation away from the page (to /targets) and gives
 *  it time to land. A blocked navigation never settles, so it is not
 *  awaited; check `router.state.location` afterwards. */
export async function tryLeave(router: AppRouter) {
  await act(async () => {
    void router.navigate({ to: '/targets' });
    await new Promise((resolve) => setTimeout(resolve, 50));
  });
}
