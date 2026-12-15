import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, requestsTo, signedIn } from '../../test/api.ts';
import { agent } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';

const OLD = '22222222-2222-4222-8222-222222222222';
const TOKEN_LIVE = '33333333-3333-4333-8333-000000000001';
const TOKEN_GONE = '33333333-3333-4333-8333-000000000002';
const future = new Date(Date.now() + 3_600_000).toISOString();

const tokens = {
  tokens: [
    { id: TOKEN_LIVE, max_uses: 3, uses: 1, expires_at: future, created_by: 'admin', created_at: '2026-12-08T12:00:00Z', revoked_at: null, agents: [agent().id] },
    { id: TOKEN_GONE, max_uses: 2, uses: 1, expires_at: future, created_by: 'alice', created_at: '2026-12-07T12:00:00Z', revoked_at: '2026-12-08T13:00:00Z', agents: [OLD] },
  ],
};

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
    'GET /api/v1/agents/tokens': () => json(tokens),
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

  it('lists the enrollment tokens to an admin and revokes one after confirmation', async () => {
    const fetchMock = mockApi({ ...routes('admin'), [`DELETE /api/v1/agents/tokens/${TOKEN_LIVE}`]: () => new Response(null, { status: 204 }) });
    renderApp('/agents');
    const table = await screen.findByRole('table', { name: 'Enrollment tokens' });
    await within(table).findByText('1 / 3');
    const [live, gone] = within(table).getAllByRole('row').slice(1);
    expect(within(live).getByText('1 / 3')).toBeInTheDocument();
    expect(within(live).getByText('Active')).toBeInTheDocument();
    expect(within(live).getByText('web-1')).toBeInTheDocument();
    expect(within(gone).getByText('Revoked')).toBeInTheDocument();
    expect(within(gone).getByText('old-1')).toBeInTheDocument();
    expect(within(gone).queryByRole('button', { name: 'Revoke token' })).not.toBeInTheDocument();

    await userEvent.click(within(live).getByRole('button', { name: 'Revoke token' }));
    await userEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Revoke token' }));
    await waitFor(() => expect(requestsTo(fetchMock, `DELETE /api/v1/agents/tokens/${TOKEN_LIVE}`)).toHaveLength(1));
  });

  it('shows no tokens to a viewer and does not ask for them', async () => {
    const fetchMock = mockApi(routes('viewer'));
    renderApp('/agents');
    await rowOf('web-1');
    expect(screen.queryByRole('table', { name: 'Enrollment tokens' })).not.toBeInTheDocument();
    expect(requestsTo(fetchMock, 'GET /api/v1/agents/tokens')).toHaveLength(0);
  });
});
