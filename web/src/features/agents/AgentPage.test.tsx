import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn } from '../../test/api.ts';
import { job } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';

const detail = {
  id: 'a-web',
  name: 'web-1',
  version: '1.4.2',
  online: true,
  revoked: false,
  last_seen_at: '2026-12-09T10:00:00Z',
  created_at: '2026-12-01T10:00:00Z',
  timezone: 'Europe/Berlin',
  orphans: [{ container: 'stray', label: 'hortix.schedule', message: 'unknown label' }],
  encryption: { hub_wide: [], keys: [], problem: '' },
};

function routes(role: 'admin' | 'viewer', overrides = {}) {
  return {
    ...signedIn(role),
    'GET /api/v1/agents/a-web': () => json(detail),
    'GET /api/v1/jobs': () => json({ jobs: [job({ agent_id: 'a-web', name: 'files' })] }),
    ...overrides,
  };
}

describe('AgentPage', () => {
  it('shows the host details, its orphans and only its jobs', async () => {
    const fetchMock = mockApi(routes('viewer'));
    renderApp('/agents/a-web');
    expect(await screen.findByRole('heading', { name: 'web-1' })).toBeInTheDocument();
    expect(screen.getByText('a-web')).toBeInTheDocument();
    expect(screen.getByText('1.4.2')).toBeInTheDocument();
    expect(screen.getByText('Europe/Berlin')).toBeInTheDocument();
    expect(screen.getByText('Online')).toBeInTheDocument();
    expect(screen.getByText('stray')).toBeInTheDocument();
    expect(screen.getByText('unknown label')).toBeInTheDocument();
    expect(await screen.findByRole('link', { name: 'files' })).toHaveAttribute('href', '/jobs/a-web/files');
    expect(new URL(requestsTo(fetchMock, 'GET /api/v1/jobs')[0].url).searchParams.get('agent')).toBe('a-web');
  });

  it('shows the details as a description list and goes back to the overview from the page header', async () => {
    const user = userEvent.setup();
    mockApi({ ...routes('viewer'), 'GET /api/v1/agents': () => json({ agents: [] }), 'GET /api/v1/targets': () => json({ targets: [] }) });
    const { history } = renderApp('/agents/a-web');
    await screen.findByRole('heading', { name: 'web-1' });
    const facts = document.querySelector('[data-slot="description-list"]') as HTMLElement;
    expect(within(facts).getAllByRole('term').map((dt) => dt.textContent)).toEqual(['ID', 'Version', 'State', 'Last seen', 'Time zone', 'Enrolled']);
    expect(within(facts).getByText('1.4.2')).toHaveClass('font-mono');
    expect(within(facts).getByText('Europe/Berlin')).toHaveClass('font-mono');
    const back = within(screen.getByRole('main')).getByRole('link', { name: 'Overview' });
    expect(back).toHaveAttribute('data-slot', 'page-header-back');
    expect(back).toHaveAttribute('href', '/');
    await user.click(back);
    await waitFor(() => expect(history.location.pathname).toBe('/'));
  });

  it('lets an admin rename the host inline', async () => {
    const fetchMock = mockApi(routes('admin', { 'PUT /api/v1/agents/a-web': () => json({ ...detail, name: 'web-2' }) }));
    renderApp('/agents/a-web');
    await userEvent.click(await screen.findByRole('button', { name: 'Rename' }));
    const input = screen.getByRole('textbox', { name: 'Name' });
    await userEvent.clear(input);
    await userEvent.type(input, 'web-2');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/agents/a-web')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'PUT /api/v1/agents/a-web')[0].clone().json()).toEqual({ name: 'web-2' });
    await waitFor(() => expect(screen.queryByRole('textbox', { name: 'Name' })).not.toBeInTheDocument());
  });

  it('keeps the rename form and shows why when the name is refused', async () => {
    mockApi(routes('admin', { 'PUT /api/v1/agents/a-web': () => problem(422, 'name is invalid') }));
    renderApp('/agents/a-web');
    await userEvent.click(await screen.findByRole('button', { name: 'Rename' }));
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('name is invalid');
    expect(screen.getByRole('textbox', { name: 'Name' })).toBeInTheDocument();
  });

  it('shows a viewer neither rename nor revoke', async () => {
    mockApi(routes('viewer'));
    renderApp('/agents/a-web');
    await screen.findByRole('heading', { name: 'web-1' });
    expect(screen.queryByRole('button', { name: 'Rename' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Revoke' })).not.toBeInTheDocument();
  });

  it('names the host in the revoke confirmation, revokes and returns to the overview', async () => {
    const fetchMock = mockApi(
      routes('admin', {
        'DELETE /api/v1/agents/a-web': () => new Response(null, { status: 204 }),
        'GET /api/v1/agents': () => json({ agents: [] }),
        'GET /api/v1/targets': () => json({ targets: [] }),
      }),
    );
    const { router } = renderApp('/agents/a-web');
    await userEvent.click(await screen.findByRole('button', { name: 'Revoke' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('Revoke host web-1?')).toBeInTheDocument();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Revoke' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'DELETE /api/v1/agents/a-web')).toHaveLength(1));
    await waitFor(() => expect(router.state.location.pathname).toBe('/'));
  });

  it('does not revoke when the confirmation is cancelled', async () => {
    const fetchMock = mockApi(routes('admin'));
    renderApp('/agents/a-web');
    await userEvent.click(await screen.findByRole('button', { name: 'Revoke' }));
    await userEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Cancel' }));
    expect(requestsTo(fetchMock, 'DELETE /api/v1/agents/a-web')).toHaveLength(0);
  });

  it.each([
    ['en', 'Offline since', /10 min\. ago/],
    ['de', 'Offline, zuletzt gesehen', /vor 10 Min/],
  ] as const)('says since when an offline host is offline (%s)', async (lang, text, ago) => {
    const seen = new Date(Date.now() - 600_000).toISOString();
    mockApi(routes('viewer', { 'GET /api/v1/agents/a-web': () => json({ ...detail, online: false, last_seen_at: seen }) }));
    renderApp('/agents/a-web', { lang });
    const state = (await screen.findByText(text, { exact: false })).closest('[data-slot="badge"]') as HTMLElement;
    expect(state).toHaveTextContent(text);
    expect(within(state).getByText(ago)).toHaveAttribute('datetime', expect.stringMatching(/^\d{4}-/));
  });

  it('shows an offline host that was never seen as just offline', async () => {
    mockApi(routes('viewer', { 'GET /api/v1/agents/a-web': () => json({ ...detail, online: false, last_seen_at: null }) }));
    renderApp('/agents/a-web');
    expect(await screen.findByText('Offline')).toBeInTheDocument();
    expect(screen.queryByText(/Offline since/)).not.toBeInTheDocument();
  });
});
