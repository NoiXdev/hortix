import { render } from '@testing-library/react';
import { createMemoryHistory } from '@tanstack/react-router';
import { App } from '../App.tsx';
import { createAppRouter } from '../router.tsx';
import { createQueryClient } from '../lib/queryClient.ts';
import type { Lang } from '../i18n/types.ts';

/**
 * renderApp renders the whole app (providers, router, guards) at `path`
 * with a fresh query client and an in-memory history. Mock the API with
 * mockApi first. The language is fixed (`en` unless given), so assertions
 * do not depend on the test machine's browser language.
 */
export function renderApp(path: string, { lang = 'en' }: { lang?: Lang } = {}) {
  const queryClient = createQueryClient({ retry: 0 });
  const history = createMemoryHistory({ initialEntries: [path] });
  const router = createAppRouter({ queryClient, history });
  const utils = render(<App router={router} queryClient={queryClient} lang={lang} />);
  return { ...utils, router, queryClient, history };
}
