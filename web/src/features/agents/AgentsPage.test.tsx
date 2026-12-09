import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { json, mockApi, signedIn } from '../../test/api.ts';
import { agent } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';

const OLD = '22222222-2222-4222-8222-222222222222';

function routes(role: 'admin' | 'viewer') {
  return {
    ...signedIn(role),
    'GET /api/v1/agents': () =>
      json({
        agents: [
          agent(),
          agent({ id: OLD, name: 'old-1', version: '0.9.0', online: false, revoked: true, last_seen_at: null }),
        ],
      }),
  };
}

const rowOf = async (name: string) => (await screen.findByRole('link', { name })).closest('tr') as HTMLElement;

describe('AgentsPage', () => {
  it('lists the hosts with id, version, state and last seen, linked to their page', async () => {
    mockApi(routes('viewer'));
    renderApp('/agents');
    expect(await screen.findByRole('heading', { name: 'Agents' })).toBeInTheDocument();

    const live = await rowOf('web-1');
    expect(within(live).getByRole('link', { name: 'web-1' })).toHaveAttribute('href', `/agents/${agent().id}`);
    expect(within(live).getByText(agent().id)).toHaveClass('font-mono');
    expect(within(live).getByText('1.0.0')).toHaveClass('font-mono');
    expect(within(live).getByText('Online')).toBeInTheDocument();
    expect(within(live).getByText(/ago|now/)).toBeInTheDocument();

    const revoked = await rowOf('old-1');
    expect(within(revoked).getByText('Revoked')).toBeInTheDocument();
    expect(within(revoked).getByText('never')).toBeInTheDocument();
  });

  it('offers Add host to an admin only', async () => {
    mockApi(routes('admin'));
    const { unmount } = renderApp('/agents');
    expect(await screen.findByRole('button', { name: 'Add host' })).toBeInTheDocument();
    unmount();

    mockApi(routes('viewer'));
    renderApp('/agents');
    await rowOf('web-1');
    expect(screen.queryByRole('button', { name: 'Add host' })).not.toBeInTheDocument();
  });
});
