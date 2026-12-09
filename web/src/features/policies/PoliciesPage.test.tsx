import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn } from '../../test/api.ts';
import { agent, policy, target } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';

const CONFIG = '/etc/hortix/hortix.yml';

function routes(role: 'admin' | 'viewer', policies = [policy({ default: true }), policy({ id: 'p2', name: 'weekly', schedule: '0 4 * * 0' })], overrides = {}) {
  return {
    ...signedIn(role),
    'GET /api/v1/status': () => json({ version: '1.2.3', agents_online: 1, agents_total: 2, config_path: CONFIG }),
    'GET /api/v1/targets': () => json({ targets: [target()] }),
    'GET /api/v1/policies': () => json({ policies }),
    'GET /api/v1/agents': () => json({ agents: [agent()] }),
    ...overrides,
  };
}

const rowOf = async (name: string) => (await screen.findByRole('cell', { name: new RegExp(name) })).closest('tr') as HTMLElement;

describe('PoliciesPage', () => {
  it('lists schedule, targets, retention and the default badge', async () => {
    mockApi(routes('viewer'));
    renderApp('/policies');
    const row = await rowOf('nightly');
    expect(within(row).getByText('Default')).toBeInTheDocument();
    expect(within(row).getByText('0 3 * * *')).toBeInTheDocument();
    expect(await within(row).findByText('offsite')).toBeInTheDocument();
    expect(within(row).getByText(/Daily 7/)).toBeInTheDocument();
  });

  it('sets the default policy', async () => {
    const fetchMock = mockApi(routes('admin', undefined, { 'POST /api/v1/policies/p2/default': () => new Response(null, { status: 204 }) }));
    renderApp('/policies');
    await userEvent.click(within(await rowOf('weekly')).getByRole('button', { name: 'Set as default' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/policies/p2/default')).toHaveLength(1));
    expect(await screen.findByText('weekly is now the default policy.')).toBeInTheDocument();
    expect(within(await rowOf('nightly')).queryByRole('button', { name: 'Set as default' })).not.toBeInTheDocument();
  });

  it('shows the message when the config file claims the default', async () => {
    mockApi(
      routes('admin', undefined, { 'POST /api/v1/policies/p2/default': () => problem(409, `managed by config file ${CONFIG}`) }),
    );
    renderApp('/policies');
    await userEvent.click(within(await rowOf('weekly')).getByRole('button', { name: 'Set as default' }));
    expect(await screen.findByText(`managed by config file ${CONFIG}`)).toBeInTheDocument();
  });

  it('gives a managed policy the badge with the file path and no edit or delete', async () => {
    mockApi(routes('admin', [policy({ managed: true })]));
    renderApp('/policies');
    const row = await rowOf('nightly');
    expect(within(row).getByText(/Managed by config/)).toHaveTextContent(`Managed by config · ${CONFIG}`);
    expect(within(row).getByRole('button', { name: 'Duplicate' })).toBeInTheDocument();
    expect(within(row).queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument();
    expect(within(row).queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument();
  });

  it('lists the referencing jobs as links when a delete is refused', async () => {
    mockApi(
      routes('admin', [policy({ id: 'p2', name: 'weekly', used_by: ['web-1/db'] })], {
        'DELETE /api/v1/policies/p2': () => problem(409, 'in use', { refs: ['web-1/db', 'default'] }),
      }),
    );
    renderApp('/policies');
    await userEvent.click(within(await rowOf('weekly')).getByRole('button', { name: 'Delete' }));
    const dialog = await screen.findByRole('dialog', { name: /Delete policy weekly/ });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
    const alert = await within(dialog).findByRole('alert');
    expect(within(alert).getByRole('link', { name: 'web-1/db' })).toHaveAttribute('href', '/jobs/11111111-1111-4111-8111-111111111111/db');
    expect(within(alert).getByText('default')).toBeInTheDocument();
    expect(within(alert).queryByRole('link', { name: 'default' })).not.toBeInTheDocument();
  });

  it('duplicates a policy under a new name', async () => {
    const fetchMock = mockApi(routes('admin', undefined, { 'POST /api/v1/policies/p2/duplicate': () => json({ id: 'p3' }, 201) }));
    renderApp('/policies');
    await userEvent.click(within(await rowOf('weekly')).getByRole('button', { name: 'Duplicate' }));
    const dialog = await screen.findByRole('dialog', { name: /Duplicate policy/ });
    await userEvent.type(within(dialog).getByLabelText('New name'), 'weekly-2');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Duplicate' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/policies/p2/duplicate')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'POST /api/v1/policies/p2/duplicate')[0].clone().json()).toEqual({ name: 'weekly-2' });
  });

  it('shows a viewer no action', async () => {
    mockApi(routes('viewer'));
    renderApp('/policies');
    const row = await rowOf('weekly');
    expect(within(row).queryByRole('button')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'New policy' })).not.toBeInTheDocument();
  });
});
