import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn } from '../../test/api.ts';
import { agent, credential } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';

const CONFIG = '/etc/hortix/hortix.yml';

function routes(role: 'admin' | 'viewer', credentials = [credential()], overrides = {}) {
  return {
    ...signedIn(role, undefined, CONFIG),
    'GET /api/v1/credentials': () => json({ credentials }),
    'GET /api/v1/agents': () => json({ agents: [agent()] }),
    ...overrides,
  };
}

const rowOf = async (id: string) => (await screen.findByRole('cell', { name: new RegExp(id) })).closest('tr') as HTMLElement;

describe('CredentialsPage', () => {
  it('lists id, user, whether a password is set and the jobs using it as links', async () => {
    const uses = [{ agent_id: agent().id, agent: 'web-1', job: 'db', allowed: true, present: true }];
    mockApi(routes('viewer', [credential({ used_by: ['web-1/db'], uses })]));
    renderApp('/credentials');
    const row = await rowOf('pg-main');
    expect(within(row).getByText('pg-main')).toHaveClass('font-mono');
    expect(within(row).getByText('postgres')).toHaveClass('font-mono');
    expect(within(row).getByText('Set')).toBeInTheDocument();
    expect(await within(row).findByRole('link', { name: 'web-1/db' })).toHaveAttribute('href', `/jobs/${agent().id}/db`);
    expect(within(row).queryByRole('button')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'New credential' })).not.toBeInTheDocument();
  });

  it('lists the jobs that still use a credential as links when a delete is refused', async () => {
    const fetchMock = mockApi(
      routes('admin', [credential({ used_by: ['web-1/db'] })], {
        'DELETE /api/v1/credentials/pg-main': () => problem(409, 'in use', { refs: ['web-1/db'] }),
      }),
    );
    renderApp('/credentials');
    await userEvent.click(within(await rowOf('pg-main')).getByRole('button', { name: 'Delete' }));
    const dialog = await screen.findByRole('dialog', { name: /Delete credential pg-main/ });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
    const alert = await within(dialog).findByRole('alert');
    expect(within(alert).getByText('in use')).toBeInTheDocument();
    expect(within(alert).getByRole('link', { name: 'web-1/db' })).toHaveAttribute('href', `/jobs/${agent().id}/db`);
    expect(requestsTo(fetchMock, 'DELETE /api/v1/credentials/pg-main')).toHaveLength(1);
    expect(screen.getByRole('dialog', { name: /Delete credential pg-main/ })).toBeInTheDocument();
  });

  it('creates a credential', async () => {
    const fetchMock = mockApi(routes('admin', [], { 'POST /api/v1/credentials': () => json({ id: 'mysql-1' }, 201) }));
    renderApp('/credentials');
    await userEvent.click(await screen.findByRole('button', { name: 'New credential' }));
    const dialog = await screen.findByRole('dialog', { name: 'New credential' });
    expect(within(dialog).getByLabelText('Password')).toHaveAttribute('type', 'password');
    await userEvent.type(within(dialog).getByLabelText('ID'), 'mysql-1');
    await userEvent.type(within(dialog).getByLabelText('User'), 'root');
    await userEvent.type(within(dialog).getByLabelText('Password'), 's3cret');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/credentials')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'POST /api/v1/credentials')[0].clone().json()).toEqual({ id: 'mysql-1', user: 'root', password: 's3cret' });
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New credential' })).not.toBeInTheDocument());
  });

  it('edits a credential without prefilling the password, and an empty one keeps it', async () => {
    const fetchMock = mockApi(routes('admin', [credential()], { 'PUT /api/v1/credentials/pg-main': () => new Response(null, { status: 204 }) }));
    renderApp('/credentials');
    await userEvent.click(within(await rowOf('pg-main')).getByRole('button', { name: 'Edit' }));
    const dialog = await screen.findByRole('dialog', { name: 'Edit credential pg-main' });
    expect(within(dialog).getByLabelText('Password')).toHaveValue('');
    expect(within(dialog).getByText(/A value is set/)).toBeInTheDocument();
    const user = within(dialog).getByLabelText('User');
    await userEvent.clear(user);
    await userEvent.type(user, 'backup');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/credentials/pg-main')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'PUT /api/v1/credentials/pg-main')[0].clone().json()).toEqual({ user: 'backup' });
  });

  it('shows a refused field next to it and keeps the input', async () => {
    mockApi(routes('admin', [], { 'POST /api/v1/credentials': () => problem(422, 'id: "pg-main" is already used') }));
    renderApp('/credentials');
    await userEvent.click(await screen.findByRole('button', { name: 'New credential' }));
    const dialog = await screen.findByRole('dialog', { name: 'New credential' });
    await userEvent.type(within(dialog).getByLabelText('ID'), 'pg-main');
    await userEvent.type(within(dialog).getByLabelText('User'), 'root');
    await userEvent.type(within(dialog).getByLabelText('Password'), 'x');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByText('"pg-main" is already used')).toBeInTheDocument();
    expect(within(dialog).getByLabelText('ID')).toHaveValue('pg-main');
  });

  it('gives a managed credential the badge and no action', async () => {
    mockApi(routes('admin', [credential({ managed: true })]));
    renderApp('/credentials');
    const row = await rowOf('pg-main');
    expect(within(row).getByText(/Managed by config/)).toHaveTextContent(`Managed by config · ${CONFIG}`);
    expect(within(row).queryByRole('button')).not.toBeInTheDocument();
  });

  it('shows each job that names a credential, waiting until an admin allows it', async () => {
    const id = agent().id;
    const uses = [
      { agent_id: id, agent: 'web-1', job: 'db', allowed: false, present: true },
      { agent_id: id, agent: 'web-1', job: 'shop', allowed: true, present: true },
    ];
    const fetchMock = mockApi(
      routes('admin', [credential({ managed: true, uses })], {
        'POST /api/v1/credentials/pg-main/allow': () => new Response(null, { status: 204 }),
        'POST /api/v1/credentials/pg-main/disallow': () => new Response(null, { status: 204 }),
      }),
    );
    renderApp('/credentials');
    const row = await rowOf('pg-main');
    const waiting = within(row).getByText('Waiting for approval').closest('li') as HTMLElement;
    expect(await within(waiting).findByRole('link', { name: 'web-1/db' })).toHaveAttribute('href', `/jobs/${id}/db`);
    const allowed = within(row).getByText('Allowed').closest('li') as HTMLElement;
    expect(within(allowed).getByRole('link', { name: 'web-1/shop' })).toBeInTheDocument();

    await userEvent.click(within(waiting).getByRole('button', { name: 'Allow' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/credentials/pg-main/allow')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'POST /api/v1/credentials/pg-main/allow')[0].clone().json()).toEqual({ agent_id: id, job: 'db' });

    await userEvent.click(within(allowed).getByRole('button', { name: 'Remove' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/credentials/pg-main/disallow')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'POST /api/v1/credentials/pg-main/disallow')[0].clone().json()).toEqual({ agent_id: id, job: 'shop' });
  });

  it('marks an allowed job that is gone and gives a viewer no buttons', async () => {
    const uses = [{ agent_id: agent().id, agent: 'web-1', job: 'old', allowed: true, present: false }];
    mockApi(routes('viewer', [credential({ uses })]));
    renderApp('/credentials');
    const row = await rowOf('pg-main');
    expect(within(row).getByText('Allowed, job gone')).toBeInTheDocument();
    expect(within(row).queryByRole('button')).not.toBeInTheDocument();
  });
});
