import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn } from '../../test/api.ts';
import { channel, webhookChannel } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';

const ago = (ms: number) => new Date(Date.now() - ms).toISOString();

function routes(channels = [channel(), webhookChannel()], overrides = {}) {
  return {
    ...signedIn('admin', 'alice', '/etc/hortix.yml'),
    'GET /api/v1/notifications': () => json({ channels }),
    ...overrides,
  };
}

async function rowOf(name: string) {
  return (await screen.findByRole('cell', { name: new RegExp(name) })).closest('tr') as HTMLElement;
}

describe('NotificationsPage', () => {
  it('lists both types with language, events, used-by and the delivery states', async () => {
    mockApi(
      routes([
        channel({ events: ['run_failed', 'run_missed'], language: 'de', used_by: ['nightly'], last_delivery: { at: ago(120_000), error: '', status: 'sent' } }),
        webhookChannel({ last_delivery: { at: ago(60_000), error: 'dial tcp: lookup hooks.example.com: no such host', status: 'pending' } }),
        webhookChannel({ id: 'c3', name: 'broken', last_delivery: { at: ago(3_600_000), error: 'smtp 535 authentication failed', status: 'failed' } }),
        webhookChannel({ id: 'c4', name: 'fresh' }),
      ]),
    );
    renderApp('/notifications');
    const mail = await rowOf('ops-mail');
    expect(within(mail).getByText('E-mail')).toBeInTheDocument();
    expect(within(mail).getByText('Deutsch')).toBeInTheDocument();
    expect(within(mail).getByText('2 events')).toBeInTheDocument();
    expect(within(mail).getByRole('link', { name: 'nightly' })).toHaveAttribute('href', '/policies');
    expect(within(mail).getByText('Sent')).toBeInTheDocument();
    expect(within(mail).getByText('2 min. ago')).toBeInTheDocument();

    const hook = await rowOf('pager');
    expect(within(hook).getByText('Webhook')).toBeInTheDocument();
    expect(within(hook).getByText('English')).toBeInTheDocument();
    expect(within(hook).getByText('All events')).toBeInTheDocument();
    const retrying = within(hook).getByText('Retrying');
    expect(retrying.closest('[title]')).toHaveAttribute('title', expect.stringContaining('no such host'));

    const broken = await rowOf('broken');
    expect(within(broken).getByText('Failed').closest('[title]')).toHaveAttribute('title', 'smtp 535 authentication failed');
    expect(within(await rowOf('fresh')).getByText('No delivery yet')).toBeInTheDocument();
  });

  it('makes the last delivery error reachable by keyboard and screen readers', async () => {
    mockApi(routes([webhookChannel({ id: 'c3', name: 'broken', last_delivery: { at: ago(3_600_000), error: 'smtp 535 authentication failed', status: 'failed' } })]));
    renderApp('/notifications');
    const broken = await rowOf('broken');
    const status = within(broken).getByText('Failed').closest('[title]') as HTMLElement;
    expect(status).toHaveAttribute('tabindex', '0');
    expect(within(status).getByText('Last error: smtp 535 authentication failed')).toHaveClass('sr-only');
  });

  it('shows a viewer the list without controls', async () => {
    mockApi({ ...routes([channel(), webhookChannel({ webhook: { signing_secret_set: true, url: 'https://hooks.example.com/…' } })]), ...signedIn('viewer') });
    renderApp('/notifications');
    await rowOf('ops-mail');
    expect(screen.queryByRole('button', { name: 'New channel' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Send test' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument();
  });

  it('shows a managed channel with the badge, without edit and delete', async () => {
    mockApi(routes([channel({ managed: true })]));
    renderApp('/notifications');
    const row = await rowOf('ops-mail');
    expect(within(row).getByText(/Managed by config/)).toBeInTheDocument();
    expect(within(row).queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument();
    expect(within(row).queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument();
    expect(within(row).getByRole('button', { name: 'Duplicate' })).toBeInTheDocument();
    expect(within(row).getByRole('button', { name: 'Send test' })).toBeInTheDocument();
  });

  it('toasts a successful test and the 502 detail of a failed one', async () => {
    const results = [new Response(null, { status: 204 }), problem(502, 'smtp: connection refused')];
    mockApi(routes([channel()], { 'POST /api/v1/notifications/c1/test': () => results.shift()! }));
    renderApp('/notifications');
    const row = await rowOf('ops-mail');
    await userEvent.click(within(row).getByRole('button', { name: 'Send test' }));
    expect(await screen.findByText('Test notification sent over ops-mail.')).toBeInTheDocument();
    await userEvent.click(within(row).getByRole('button', { name: 'Send test' }));
    expect(await screen.findByText('smtp: connection refused')).toBeInTheDocument();
  });

  it('refuses to delete a channel in use and lists the policies', async () => {
    mockApi(routes([channel({ used_by: ['nightly'] })], { 'DELETE /api/v1/notifications/c1': () => problem(409, 'in use', { refs: ['nightly'] }) }));
    renderApp('/notifications');
    const row = await rowOf('ops-mail');
    await userEvent.click(within(row).getByRole('button', { name: 'Delete' }));
    const dialog = await screen.findByRole('dialog', { name: /Delete channel ops-mail/ });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
    expect(await within(dialog).findByText(/Still used by/)).toBeInTheDocument();
    expect(within(dialog).getByRole('link', { name: 'nightly' })).toHaveAttribute('href', '/policies');
  });

  it('deletes an unused channel', async () => {
    const fetchMock = mockApi(routes([channel()], { 'DELETE /api/v1/notifications/c1': () => new Response(null, { status: 204 }) }));
    renderApp('/notifications');
    const row = await rowOf('ops-mail');
    await userEvent.click(within(row).getByRole('button', { name: 'Delete' }));
    const dialog = await screen.findByRole('dialog', { name: /Delete channel/ });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'DELETE /api/v1/notifications/c1')).toHaveLength(1));
  });

  it('duplicates a channel under a new name', async () => {
    const fetchMock = mockApi(routes([channel()], { 'POST /api/v1/notifications/c1/duplicate': () => json({ id: 'c9' }, 201) }));
    renderApp('/notifications');
    const row = await rowOf('ops-mail');
    await userEvent.click(within(row).getByRole('button', { name: 'Duplicate' }));
    const dialog = await screen.findByRole('dialog', { name: /Duplicate channel/ });
    await userEvent.type(within(dialog).getByLabelText('New name'), 'ops-mail-2');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Duplicate' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/notifications/c1/duplicate')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'POST /api/v1/notifications/c1/duplicate')[0].clone().json()).toEqual({ name: 'ops-mail-2' });
  });
});
