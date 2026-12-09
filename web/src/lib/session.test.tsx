import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor } from '@testing-library/react';
import { api } from '../api/client.ts';
import { json, mockApi, problem, signedIn } from '../test/api.ts';
import { renderApp } from '../test/render.tsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('TestSessionExpiryRedirectsOnce', () => {
  it('sends two parallel 401s to the login page exactly once', async () => {
    mockApi({
      ...signedIn('admin'),
      'GET /api/v1/agents': () => problem(401, 'unauthorized'),
    });
    const { router } = renderApp('/agents');
    await screen.findByRole('heading', { name: 'Agents' });
    const navigate = vi.spyOn(router, 'navigate');

    await Promise.allSettled([api.GET('/api/v1/agents'), api.GET('/api/v1/agents')]);

    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(router.state.location.search).toEqual({ next: '/agents' });
    expect(navigate).toHaveBeenCalledTimes(1);
    expect(await screen.findByRole('button', { name: 'Sign in' })).toBeInTheDocument();
  });

  it('drops the cached data of the ended session', async () => {
    mockApi({
      ...signedIn('admin'),
      'GET /api/v1/agents': () => problem(401, 'unauthorized'),
    });
    const { router, queryClient } = renderApp('/agents');
    await screen.findByRole('heading', { name: 'Agents' });

    await api.GET('/api/v1/agents').catch(() => undefined);

    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    await waitFor(() => expect(queryClient.getQueryData(['session'])).toBeUndefined());
  });

  it('does not treat a wrong password as an ended session', async () => {
    mockApi({
      'GET /api/v1/setup/status': () => json({ needed: false }),
      'POST /api/v1/session': () => problem(401, 'invalid username or password'),
    });
    const { router } = renderApp('/login?next=/targets');
    const navigate = vi.spyOn(router, 'navigate');

    await api.POST('/api/v1/session', { body: { username: 'a', password: 'b' } }).catch(() => undefined);

    expect(navigate).not.toHaveBeenCalled();
    expect(router.state.location.search).toEqual({ next: '/targets' });
  });
});
