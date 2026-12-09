import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn } from '../../test/api.ts';
import { target } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';

const CONFIG = '/etc/hortix/hortix.yml';

function routes(role: 'admin' | 'viewer', targets = [target()], overrides = {}) {
  return {
    ...signedIn(role),
    'GET /api/v1/status': () => json({ version: '1.2.3', agents_online: 1, agents_total: 2, config_path: CONFIG }),
    'GET /api/v1/targets': () => json({ targets }),
    ...overrides,
  };
}

const rowOf = async (name: string) => (await screen.findByRole('cell', { name: new RegExp(name) })).closest('tr') as HTMLElement;

describe('TargetsPage', () => {
  it('lists targets with type, latest size and policies as links', async () => {
    mockApi(routes('viewer', [target({ latest_size_bytes: 3 * 1024 * 1024, used_by: ['nightly'] })]));
    renderApp('/targets');
    const row = await rowOf('offsite');
    expect(within(row).getByText('3.0 MiB')).toBeInTheDocument();
    expect(within(row).getByText('S3')).toBeInTheDocument();
    expect(within(row).getByRole('link', { name: 'nightly' })).toHaveAttribute('href', '/policies');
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
