import { describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { api } from '../../api/client.ts';
import { json, mockApi, problem, requestsTo, signedIn } from '../../test/api.ts';
import { agent } from '../../test/fixtures.ts';
import { renderApp, tryLeave } from '../../test/render.tsx';
import { pressOutside } from '../../test/dialog.ts';
import { secretPlaces } from '../../test/secrets.ts';

const TOKEN = 'hxe1.AAAAAAAAAAAAAAAAAAAAAA.c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0LXh4eHg.cGluLXBpbi1waW4tcGluLXBpbi1waW4tcGluLXBpbi14';

function routes(hubUrl = 'hub.lan:8443', overrides = {}) {
  return {
    ...signedIn('admin'),
    'GET /api/v1/agents': () => json({ agents: [agent()] }),
    'POST /api/v1/agents/tokens': () => json({ token: TOKEN, expires_at: '2026-12-10T12:00:00Z', hub_url: hubUrl }, 201),
    ...overrides,
  };
}

async function openDialog() {
  await userEvent.click(await screen.findByRole('button', { name: 'Add host' }));
  return screen.findByRole('dialog', { name: 'Add a host' });
}

async function createToken(dialog: HTMLElement, name = 'db-2') {
  await userEvent.type(within(dialog).getByLabelText('Host name'), name);
  await userEvent.click(within(dialog).getByRole('button', { name: 'Create token' }));
  return within(dialog).findByLabelText('Enrollment token');
}

describe('EnrollDialog', () => {
  it('traps focus in the dialog and returns it to the opener', async () => {
    mockApi(routes());
    renderApp('/agents');
    const opener = await screen.findByRole('button', { name: 'Add host' });
    await userEvent.click(opener);
    const dialog = await screen.findByRole('dialog', { name: 'Add a host' });
    for (let i = 0; i < 12; i++) {
      await userEvent.tab();
      expect(dialog).toContainElement(document.activeElement as HTMLElement);
    }
    await userEvent.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(opener).toHaveFocus();
  });

  it('shows the token once with a compose snippet that carries it, the hub URL and the version', async () => {
    const fetchMock = mockApi(routes());
    renderApp('/agents');
    const dialog = await openDialog();
    const maxUses = within(dialog).getByLabelText('Max uses');
    const ttl = within(dialog).getByLabelText('Valid for');
    expect(maxUses).toHaveValue('1');
    expect(ttl).toHaveValue('24h');
    await userEvent.clear(maxUses);
    await userEvent.type(maxUses, '3');
    await userEvent.clear(ttl);
    await userEvent.type(ttl, '2h');
    const token = await createToken(dialog);

    expect(token).toHaveTextContent(TOKEN);
    expect(within(dialog).getByText(TOKEN)).toHaveClass('font-mono');
    expect(await requestsTo(fetchMock, 'POST /api/v1/agents/tokens')[0].clone().json()).toEqual({ max_uses: 3, ttl: '2h' });
    const snippet = within(dialog).getByLabelText('Docker Compose for the new host');
    expect(snippet.querySelector('pre')?.textContent).toBe(
      [
        'services:',
        '  hortix-agent:',
        '    image: noixdev/hortix:1.2.3',
        '    command: agent',
        '    restart: unless-stopped',
        '    stop_grace_period: 2m',
        '    hostname: "db-2"',
        '    environment:',
        '      HORTIX_HUB_URL: "hub.lan:8443"',
        `      HORTIX_ENROLL_TOKEN: ${TOKEN}`,
        '      HORTIX_AGENT_NAME: "db-2"',
        '    volumes:',
        '      - /var/run/docker.sock:/var/run/docker.sock',
        '      - hortix-agent:/var/lib/hortix',
        'volumes:',
        '  hortix-agent:',
        '',
      ].join('\n'),
    );
    expect(within(dialog).queryByText(/hub.grpc_public_addr/)).not.toBeInTheDocument();
  });

  it('keeps the token out of every cache, storage and the URL, and does not show it again after reopening', async () => {
    mockApi(routes());
    const ctx = renderApp('/agents');
    const dialog = await openDialog();
    await createToken(dialog);
    // While shown, only the dialog's own state holds it.
    expect(secretPlaces(TOKEN, ctx)).toEqual([]);

    await userEvent.click(within(dialog).getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Add a host' })).not.toBeInTheDocument());
    expect(document.body.textContent).not.toContain(TOKEN);
    expect(secretPlaces(TOKEN, ctx)).toEqual([]);

    const again = await openDialog();
    expect(within(again).getByRole('button', { name: 'Create token' })).toBeInTheDocument();
    expect(within(again).queryByLabelText('Enrollment token')).not.toBeInTheDocument();
    expect(document.body.textContent).not.toContain(TOKEN);
  });

  it('keeps a shown token against Escape, a press outside and a route change until Done', async () => {
    mockApi(routes());
    const { router } = renderApp('/agents');
    const dialog = await openDialog();
    await createToken(dialog);

    await userEvent.keyboard('{Escape}');
    await pressOutside();
    await tryLeave(router);

    expect(router.state.location.pathname).toBe('/agents');
    expect(dialog).toBeInTheDocument();
    expect(within(dialog).queryByRole('button', { name: 'Close' })).not.toBeInTheDocument();
    expect(screen.getByRole('dialog', { name: 'Add a host' })).toBe(dialog);
    expect(within(dialog).getByLabelText('Enrollment token')).toHaveTextContent(TOKEN);

    await userEvent.click(within(dialog).getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Add a host' })).not.toBeInTheDocument());
    await act(() => router.navigate({ to: '/targets' }));
    expect(router.state.location.pathname).toBe('/targets');
  });

  it('keeps the token when the session ends while it is shown, and goes to login on the next 401 after Done', async () => {
    let expired = false;
    mockApi(routes('hub.lan:8443', { 'GET /api/v1/jobs': () => (expired ? problem(401, 'unauthorized') : json({ jobs: [] })) }));
    const { router, queryClient } = renderApp('/agents');
    const dialog = await openDialog();
    await createToken(dialog);

    expired = true;
    await act(async () => {
      await api.GET('/api/v1/jobs').catch(() => undefined);
      await new Promise((resolve) => setTimeout(resolve, 50));
    });
    expect(router.state.location.pathname).toBe('/agents');
    expect(within(dialog).getByLabelText('Enrollment token')).toHaveTextContent(TOKEN);
    // Nothing is dropped from the cache of a page the user is still on.
    expect(queryClient.getQueryData(['session'])).toBeDefined();

    await userEvent.click(within(dialog).getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Add a host' })).not.toBeInTheDocument());
    await act(() => api.GET('/api/v1/jobs').catch(() => undefined));

    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(router.state.location.search).toEqual({ next: '/agents' });
    await waitFor(() => expect(queryClient.getQueryData(['session'])).toBeUndefined());
    expect(document.body.textContent).not.toContain(TOKEN);
  });

  it('shows the token of a request that runs through Escape and a press outside', async () => {
    let answer!: () => void;
    mockApi(
      routes('hub.lan:8443', {
        'POST /api/v1/agents/tokens': () =>
          new Promise<Response>((resolve) => {
            answer = () => resolve(json({ token: TOKEN, expires_at: '2026-12-10T12:00:00Z', hub_url: 'hub.lan:8443' }, 201));
          }),
      }),
    );
    const { router } = renderApp('/agents');
    const dialog = await openDialog();
    await userEvent.type(within(dialog).getByLabelText('Host name'), 'db-2');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create token' }));
    await waitFor(() => expect(answer).toBeTypeOf('function'));

    await userEvent.keyboard('{Escape}');
    await pressOutside();
    await tryLeave(router);
    expect(router.state.location.pathname).toBe('/agents');
    expect(dialog).toBeInTheDocument();
    expect(within(dialog).queryByRole('button', { name: 'Close' })).not.toBeInTheDocument();

    act(() => answer());
    expect(await within(dialog).findByLabelText('Enrollment token')).toHaveTextContent(TOKEN);
  });

  it('creates no token before the hub version is known, and says why when it cannot be read', async () => {
    mockApi(routes('hub.lan:8443', { 'GET /api/v1/status': () => problem(500, 'status broke') }));
    renderApp('/agents');
    const dialog = await openDialog();
    expect(await within(dialog).findByText('status broke')).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: 'Create token' })).toBeDisabled();
  });

  it('waits for the hub version before a token can be created', async () => {
    let status!: () => void;
    mockApi(
      routes('hub.lan:8443', {
        'GET /api/v1/status': () =>
          new Promise<Response>((resolve) => {
            status = () => resolve(json({ version: '2.0.0', agents_online: 0, agents_total: 0 }));
          }),
      }),
    );
    renderApp('/agents');
    const dialog = await openDialog();
    const create = within(dialog).getByRole('button', { name: 'Create token' });
    expect(create).toBeDisabled();
    act(() => status());
    await waitFor(() => expect(create).toBeEnabled());
    await createToken(dialog);
    expect(within(dialog).getByLabelText('Docker Compose for the new host')).toHaveTextContent('image: noixdev/hortix:2.0.0');
  });

  it('asks for hub.grpc_public_addr and uses a placeholder when the hub has no public address', async () => {
    mockApi(routes(''));
    renderApp('/agents');
    const dialog = await openDialog();
    await createToken(dialog);
    expect(within(dialog).getByText(/hub\.grpc_public_addr/).closest('[data-slot="callout"]')).toHaveAttribute('data-tone', 'warning');
    expect(within(dialog).getByLabelText('Docker Compose for the new host')).toHaveTextContent('HORTIX_HUB_URL: "hub.example.com:8443"');
  });

  it('copies the token to the clipboard', async () => {
    const user = userEvent.setup();
    mockApi(routes());
    renderApp('/agents');
    await user.click(await screen.findByRole('button', { name: 'Add host' }));
    const dialog = await screen.findByRole('dialog', { name: 'Add a host' });
    await user.type(within(dialog).getByLabelText('Host name'), 'db-2');
    await user.click(within(dialog).getByRole('button', { name: 'Create token' }));
    await within(dialog).findByLabelText('Enrollment token');
    await user.click(within(dialog).getByRole('button', { name: 'Copy Enrollment token' }));
    expect(await navigator.clipboard.readText()).toBe(TOKEN);
    const status = within(within(dialog).getByLabelText('Enrollment token')).getByRole('status');
    expect(status).toHaveTextContent('Copied');
    expect(status).not.toHaveTextContent(TOKEN);
  });

  it('selects the token for a manual copy when the clipboard is refused', async () => {
    const user = userEvent.setup();
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new DOMException('denied', 'NotAllowedError'));
    mockApi(routes());
    renderApp('/agents');
    await user.click(await screen.findByRole('button', { name: 'Add host' }));
    const dialog = await screen.findByRole('dialog', { name: 'Add a host' });
    await user.type(within(dialog).getByLabelText('Host name'), 'db-2');
    await user.click(within(dialog).getByRole('button', { name: 'Create token' }));
    await within(dialog).findByLabelText('Enrollment token');
    await user.click(within(dialog).getByRole('button', { name: 'Copy Enrollment token' }));
    expect(await within(within(dialog).getByLabelText('Enrollment token')).findByRole('status')).toHaveTextContent(/Press .* to copy/);
    expect(window.getSelection()?.toString()).toBe(TOKEN);
    expect(within(dialog).getByLabelText('Enrollment token')).toHaveTextContent(TOKEN);
  });

  it('refuses a TTL outside 5m to 720h without a request', async () => {
    const fetchMock = mockApi(routes());
    renderApp('/agents');
    const dialog = await openDialog();
    const ttl = within(dialog).getByLabelText('Valid for');
    await userEvent.clear(ttl);
    await userEvent.type(ttl, '721h');
    await userEvent.type(within(dialog).getByLabelText('Host name'), 'db-2');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create token' }));
    expect(await within(dialog).findByText(/from 5m to 720h/, { selector: '[role="alert"]' })).toBeInTheDocument();
    expect(requestsTo(fetchMock, 'POST /api/v1/agents/tokens')).toHaveLength(0);
  });

  it('keeps the form and shows the refusal of the hub', async () => {
    mockApi(routes('hub.lan:8443', { 'POST /api/v1/agents/tokens': () => problem(422, 'ttl must be a duration from 5m to 720h') }));
    renderApp('/agents');
    const dialog = await openDialog();
    await userEvent.type(within(dialog).getByLabelText('Host name'), 'db-2');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create token' }));
    expect(await within(dialog).findByText('ttl must be a duration from 5m to 720h')).toBeInTheDocument();
    expect(within(dialog).getByLabelText('Host name')).toHaveValue('db-2');
  });
});
