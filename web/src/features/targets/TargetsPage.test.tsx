import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn } from '../../test/api.ts';
import { agent, sftpTarget, target } from '../../test/fixtures.ts';
import { chooseOption } from '../../test/select.ts';
import { renderApp } from '../../test/render.tsx';

const CONFIG = '/etc/hortix/hortix.yml';

function routes(role: 'admin' | 'viewer', targets = [target()], overrides = {}) {
  return {
    ...signedIn(role, undefined, CONFIG),
    'GET /api/v1/targets': () => json({ targets }),
    ...overrides,
  };
}

const rowOf = async (name: string) => (await screen.findByRole('cell', { name: new RegExp(name) })).closest('tr') as HTMLElement;

describe('TargetsPage', () => {
  it('shows the empty-table text when there are no targets', async () => {
    mockApi(routes('viewer', []));
    renderApp('/targets');
    const table = await screen.findByRole('table', { name: 'Targets' });
    // The row says "Loading…" until the list is in, then the empty text.
    await waitFor(() => expect(within(table).getByRole('status')).toHaveTextContent('No targets yet.'));
  });

  it('lists targets with type, latest size and policies as links', async () => {
    mockApi(routes('viewer', [target({ latest_size_bytes: 3 * 1024 * 1024, used_by: ['nightly'] })]));
    renderApp('/targets');
    const row = await rowOf('offsite');
    expect(within(row).getByText('3.0 MiB')).toBeInTheDocument();
    expect(within(row).getByText('S3')).toBeInTheDocument();
    expect(within(row).getByRole('link', { name: 'nightly' })).toHaveAttribute('href', '/policies');
  });

  it('shows an SFTP target with its type and address, and no S3 summary', async () => {
    mockApi(routes('viewer', [sftpTarget()]));
    renderApp('/targets');
    const row = await rowOf('^nas$');
    expect(within(row).getByText('SFTP')).toBeInTheDocument();
    expect(within(row).queryByText('S3')).not.toBeInTheDocument();
    expect(within(row).getByText('sftp://backup@nas.lan:2222/srv/hortix')).toBeInTheDocument();
  });

  it('gives a managed target the badge with the file path and only Duplicate', async () => {
    mockApi(routes('admin', [target({ managed: true })]));
    renderApp('/targets');
    const row = await rowOf('offsite');
    expect(within(row).getByText(/Managed by config/)).toHaveTextContent(`Managed by config · ${CONFIG}`);
    expect(within(row).getByRole('button', { name: 'Duplicate' })).toBeInTheDocument();
    expect(within(row).queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument();
    expect(within(row).queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument();
  });

  it('marks a target removed from the config but still used', async () => {
    mockApi(routes('admin', [target({ managed: true, config_removed: true, used_by: ['nightly'] })]));
    renderApp('/targets');
    const row = await rowOf('offsite');
    expect(within(row).getByText('Removed from config, still in use')).toBeInTheDocument();
  });

  it('duplicates a target under a new name', async () => {
    const fetchMock = mockApi(routes('admin', [target({ managed: true })], { 'POST /api/v1/targets/t1/duplicate': () => json({ id: 't2' }, 201) }));
    renderApp('/targets');
    await userEvent.click(within(await rowOf('offsite')).getByRole('button', { name: 'Duplicate' }));
    const dialog = await screen.findByRole('dialog', { name: /Duplicate target/ });
    await userEvent.type(within(dialog).getByLabelText('New name'), 'offsite-copy');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Duplicate' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/targets/t1/duplicate')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'POST /api/v1/targets/t1/duplicate')[0].clone().json()).toEqual({ name: 'offsite-copy' });
  });

  it('lists the referencing policies as links when a delete is refused', async () => {
    const fetchMock = mockApi(
      routes('admin', [target({ used_by: ['nightly'] })], { 'DELETE /api/v1/targets/t1': () => problem(409, 'in use', { refs: ['nightly'] }) }),
    );
    renderApp('/targets');
    await userEvent.click(within(await rowOf('offsite')).getByRole('button', { name: 'Delete' }));
    const dialog = await screen.findByRole('dialog', { name: /Delete target offsite/ });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
    const alert = await within(dialog).findByRole('alert');
    expect(within(alert).getByText('in use')).toBeInTheDocument();
    expect(within(alert).getByRole('link', { name: 'nightly' })).toHaveAttribute('href', '/policies');
    expect(requestsTo(fetchMock, 'DELETE /api/v1/targets/t1')).toHaveLength(1);
    expect(screen.getByRole('dialog', { name: /Delete target offsite/ })).toBeInTheDocument();
  });

  it('deletes an unused target', async () => {
    const fetchMock = mockApi(routes('admin', [target()], { 'DELETE /api/v1/targets/t1': () => new Response(null, { status: 204 }) }));
    renderApp('/targets');
    await userEvent.click(within(await rowOf('offsite')).getByRole('button', { name: 'Delete' }));
    const dialog = await screen.findByRole('dialog', { name: /Delete target offsite/ });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'DELETE /api/v1/targets/t1')).toHaveLength(1));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: /Delete target/ })).not.toBeInTheDocument());
  });

  it('shows a viewer no action', async () => {
    mockApi(routes('viewer'));
    renderApp('/targets');
    const row = await rowOf('offsite');
    expect(within(row).queryByRole('button')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'New target' })).not.toBeInTheDocument();
  });
});

describe('ManagedBadge reachability', () => {
  it('is a tab stop whose hint is its accessible description once focused', async () => {
    const user = userEvent.setup();
    mockApi(routes('admin', [target({ managed: true })]));
    renderApp('/targets');
    const badge = await screen.findByText(/Managed by config/);
    await user.tab();
    const stop = badge.closest('[tabindex="0"]') as HTMLElement | null;
    expect(stop).not.toBeNull();
    stop!.focus();
    expect(await screen.findByRole('tooltip')).toHaveTextContent(/read-only|config/i);
  });

  it('gives a host its own S3 key and removes another one, managed target included', async () => {
    const web = agent();
    const db = agent({ id: '22222222-2222-4222-8222-222222222222', name: 'db-1' });
    const fetchMock = mockApi(
      routes('admin', [target({ managed: true, agent_keys: [{ agent_id: db.id, agent: 'db-1', updated_at: '2026-12-08T10:00:00Z' }] })], {
        'GET /api/v1/agents': () => json({ agents: [web, db] }),
        [`PUT /api/v1/targets/t1/agent-keys/${web.id}`]: () => new Response(null, { status: 204 }),
        [`DELETE /api/v1/targets/t1/agent-keys/${db.id}`]: () => new Response(null, { status: 204 }),
      }),
    );
    renderApp('/targets');
    const row = await rowOf('offsite');
    expect(within(row).getByText('Own keys: 1 host')).toBeInTheDocument();
    await userEvent.click(within(row).getByRole('button', { name: 'Host keys' }));
    const dialog = await screen.findByRole('dialog', { name: 'Host keys for offsite' });

    const own = within(within(dialog).getByRole('list')).getByText('db-1').closest('li') as HTMLElement;
    await userEvent.click(within(own).getByRole('button', { name: 'Remove' }));
    await waitFor(() => expect(requestsTo(fetchMock, `DELETE /api/v1/targets/t1/agent-keys/${db.id}`)).toHaveLength(1));

    await chooseOption('Host', web.name, dialog);
    await userEvent.type(within(dialog).getByLabelText('Access key'), 'AK-web');
    await userEvent.type(within(dialog).getByLabelText('Secret key'), 'SK-web');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save key' }));
    await waitFor(() => expect(requestsTo(fetchMock, `PUT /api/v1/targets/t1/agent-keys/${web.id}`)).toHaveLength(1));
    expect(await requestsTo(fetchMock, `PUT /api/v1/targets/t1/agent-keys/${web.id}`)[0].clone().json()).toEqual({ access_key: 'AK-web', secret_key: 'SK-web' });
  });

  it('asks an SFTP host key for a private key and an optional user', async () => {
    const web = agent();
    const fetchMock = mockApi(
      routes('admin', [sftpTarget()], {
        'GET /api/v1/agents': () => json({ agents: [web] }),
        [`PUT /api/v1/targets/${sftpTarget().id}/agent-keys/${web.id}`]: () => new Response(null, { status: 204 }),
      }),
    );
    renderApp('/targets');
    await userEvent.click(within(await rowOf('^nas$')).getByRole('button', { name: 'Host keys' }));
    const dialog = await screen.findByRole('dialog', { name: 'Host keys for nas' });
    expect(within(dialog).queryByLabelText('Access key')).not.toBeInTheDocument();
    await chooseOption('Host', web.name, dialog);
    await userEvent.type(within(dialog).getByLabelText('Private key'), 'PK-web');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save key' }));
    const put = `PUT /api/v1/targets/${sftpTarget().id}/agent-keys/${web.id}`;
    await waitFor(() => expect(requestsTo(fetchMock, put)).toHaveLength(1));
    expect(await requestsTo(fetchMock, put)[0].clone().json()).toEqual({ private_key: 'PK-web' });
  });
});
