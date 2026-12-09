import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn } from '../../test/api.ts';
import { channel, webhookChannel } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';
import { secretPlaces } from '../../test/secrets.ts';

function routes(channels = [channel(), webhookChannel()], overrides = {}) {
  return {
    ...signedIn('admin'),
    'GET /api/v1/notifications': () => json({ channels }),
    ...overrides,
  };
}

async function openNew() {
  await userEvent.click(await screen.findByRole('button', { name: 'New channel' }));
  return screen.findByRole('dialog', { name: 'New channel' });
}

async function openEdit(name: string) {
  const row = (await screen.findByRole('cell', { name: new RegExp(name) })).closest('tr') as HTMLElement;
  await userEvent.click(within(row).getByRole('button', { name: 'Edit' }));
  return screen.findByRole('dialog', { name: /Edit channel/ });
}

async function fillEmail(dialog: HTMLElement) {
  await userEvent.type(within(dialog).getByLabelText('Name'), 'ops');
  await userEvent.type(within(dialog).getByLabelText('Host'), 'smtp.example.com');
  await userEvent.type(within(dialog).getByLabelText('From'), 'hortix@example.com');
  await userEvent.type(within(dialog).getByLabelText('Recipients'), 'a@example.com{enter}b@example.com');
}

const save = (dialog: HTMLElement) => userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));

describe('ChannelForm', () => {
  it('creates an e-mail channel and sends the exact body', async () => {
    const fetchMock = mockApi(routes([], { 'POST /api/v1/notifications': () => json({ id: 'c9' }, 201) }));
    renderApp('/notifications');
    const dialog = await openNew();
    await fillEmail(dialog);
    await userEvent.type(within(dialog).getByLabelText('Port'), '2525');
    await userEvent.selectOptions(within(dialog).getByLabelText('Security'), 'tls');
    await userEvent.type(within(dialog).getByLabelText('Username'), 'mailer');
    await userEvent.type(within(dialog).getByLabelText('Password'), 's3cret-pass');
    await save(dialog);
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/notifications')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'POST /api/v1/notifications')[0].clone().json()).toEqual({
      name: 'ops',
      type: 'email',
      language: 'en',
      events: [],
      email: {
        host: 'smtp.example.com',
        port: 2525,
        security: 'tls',
        username: 'mailer',
        password: 's3cret-pass',
        from: 'hortix@example.com',
        to: ['a@example.com', 'b@example.com'],
      },
    });
  });

  it('creates a webhook channel with a signing secret', async () => {
    const fetchMock = mockApi(routes([], { 'POST /api/v1/notifications': () => json({ id: 'c9' }, 201) }));
    renderApp('/notifications');
    const dialog = await openNew();
    await userEvent.selectOptions(within(dialog).getByLabelText('Type'), 'webhook');
    expect(within(dialog).queryByLabelText('Host')).not.toBeInTheDocument();
    await userEvent.type(within(dialog).getByLabelText('Name'), 'pager');
    await userEvent.type(within(dialog).getByLabelText('URL'), 'https://hooks.example.com/x');
    await userEvent.type(within(dialog).getByLabelText('Signing secret'), 'whsec-1');
    await userEvent.selectOptions(within(dialog).getByLabelText('Language'), 'de');
    await save(dialog);
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/notifications')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'POST /api/v1/notifications')[0].clone().json()).toEqual({
      name: 'pager',
      type: 'webhook',
      language: 'de',
      events: [],
      webhook: { url: 'https://hooks.example.com/x', signing_secret: 'whsec-1' },
    });
  });

  it('starts with every event checked and sends only the checked ones', async () => {
    const fetchMock = mockApi(routes([], { 'POST /api/v1/notifications': () => json({ id: 'c9' }, 201) }));
    renderApp('/notifications');
    const dialog = await openNew();
    await fillEmail(dialog);
    const events = within(dialog).getByRole('group', { name: 'Events' });
    expect(within(events).getAllByRole('checkbox')).toHaveLength(7);
    for (const box of within(events).getAllByRole('checkbox')) expect(box).toBeChecked();
    await userEvent.click(within(events).getByRole('checkbox', { name: /Restore finished/ }));
    await userEvent.click(within(events).getByRole('checkbox', { name: /Restore failed/ }));
    await save(dialog);
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/notifications')).toHaveLength(1));
    const first = await requestsTo(fetchMock, 'POST /api/v1/notifications')[0].clone().json();
    expect(first.events).toEqual(['run_failed', 'run_missed', 'run_recovered', 'agent_offline', 'agent_online']);
  });

  it('sends events: [] when every box is checked', async () => {
    const fetchMock = mockApi(routes([], { 'POST /api/v1/notifications': () => json({ id: 'c9' }, 201) }));
    renderApp('/notifications');
    const dialog = await openNew();
    await fillEmail(dialog);
    const box = within(dialog).getByRole('checkbox', { name: /Run failed/ });
    await userEvent.click(box);
    await userEvent.click(box);
    await save(dialog);
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/notifications')).toHaveLength(1));
    expect((await requestsTo(fetchMock, 'POST /api/v1/notifications')[0].clone().json()).events).toEqual([]);
  });

  it('requires at least one event', async () => {
    const fetchMock = mockApi(routes([], { 'POST /api/v1/notifications': () => json({ id: 'c9' }, 201) }));
    renderApp('/notifications');
    const dialog = await openNew();
    await fillEmail(dialog);
    for (const box of within(dialog).getAllByRole('checkbox')) await userEvent.click(box);
    await save(dialog);
    expect(await within(dialog).findByText('Select at least one event.')).toBeInTheDocument();
    expect(requestsTo(fetchMock, 'POST /api/v1/notifications')).toHaveLength(0);
  });

  it('requires host, from and a recipient, and checks the port', async () => {
    const fetchMock = mockApi(routes([], { 'POST /api/v1/notifications': () => json({ id: 'c9' }, 201) }));
    renderApp('/notifications');
    const dialog = await openNew();
    await userEvent.type(within(dialog).getByLabelText('Name'), 'ops');
    await userEvent.type(within(dialog).getByLabelText('Port'), '99999');
    await save(dialog);
    expect(await within(dialog).findAllByText('Required.')).toHaveLength(3);
    expect(within(dialog).getByText(/Must be a number from 1 to 65535/)).toBeInTheDocument();
    expect(requestsTo(fetchMock, 'POST /api/v1/notifications')).toHaveLength(0);
  });

  it('requires a username with a password', async () => {
    const fetchMock = mockApi(routes([], { 'POST /api/v1/notifications': () => json({ id: 'c9' }, 201) }));
    renderApp('/notifications');
    const dialog = await openNew();
    await fillEmail(dialog);
    await userEvent.type(within(dialog).getByLabelText('Password'), 'pw');
    await save(dialog);
    expect(await within(dialog).findByText('A password needs a username.')).toBeInTheDocument();
    expect(requestsTo(fetchMock, 'POST /api/v1/notifications')).toHaveLength(0);
  });

  it('warns about unencrypted mail when the security is none', async () => {
    mockApi(routes([]));
    renderApp('/notifications');
    const dialog = await openNew();
    expect(within(dialog).queryByText(/sent unencrypted/)).not.toBeInTheDocument();
    await userEvent.selectOptions(within(dialog).getByLabelText('Security'), 'none');
    expect(within(dialog).getByText(/sent unencrypted/)).toBeInTheDocument();
  });

  it('edits an e-mail channel: type is fixed, secrets stay empty and are omitted', async () => {
    const fetchMock = mockApi(routes([channel({ events: ['run_failed'], language: 'de' })], { 'PUT /api/v1/notifications/c1': () => new Response(null, { status: 204 }) }));
    renderApp('/notifications');
    const dialog = await openEdit('ops-mail');
    expect(within(dialog).queryByRole('combobox', { name: 'Type' })).not.toBeInTheDocument();
    expect(within(dialog).getByLabelText('Host')).toHaveValue('smtp.example.com');
    expect(within(dialog).getByLabelText('Recipients')).toHaveValue('ops@example.com');
    expect(within(dialog).getByLabelText('Language')).toHaveValue('de');
    expect(within(dialog).getByLabelText('Password')).toHaveValue('');
    expect(within(dialog).getByText(/is set/)).toBeInTheDocument();
    expect(within(dialog).getByRole('checkbox', { name: /Run failed/ })).toBeChecked();
    expect(within(dialog).getByRole('checkbox', { name: /Run missed/ })).not.toBeChecked();
    await save(dialog);
    await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/notifications/c1')).toHaveLength(1));
    const body = await requestsTo(fetchMock, 'PUT /api/v1/notifications/c1')[0].clone().json();
    expect(body).toEqual({
      name: 'ops-mail',
      type: 'email',
      language: 'de',
      events: ['run_failed'],
      email: { host: 'smtp.example.com', port: 587, security: 'starttls', username: 'mailer', from: 'hortix@example.com', to: ['ops@example.com'] },
    });
  });

  it('edits a webhook: the signing secret is only sent when typed, and cannot be removed', async () => {
    const fetchMock = mockApi(routes([webhookChannel()], { 'PUT /api/v1/notifications/c2': () => new Response(null, { status: 204 }) }));
    renderApp('/notifications');
    let dialog = await openEdit('pager');
    expect(within(dialog).getByLabelText('URL')).toHaveValue('https://hooks.example.com/abc123');
    expect(within(dialog).getByLabelText('Signing secret')).toHaveValue('');
    expect(within(dialog).queryByRole('button', { name: /remove|clear/i })).not.toBeInTheDocument();
    await save(dialog);
    await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/notifications/c2')).toHaveLength(1));
    expect((await requestsTo(fetchMock, 'PUT /api/v1/notifications/c2')[0].clone().json()).webhook).toEqual({ url: 'https://hooks.example.com/abc123' });
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());

    dialog = await openEdit('pager');
    await userEvent.type(within(dialog).getByLabelText('Signing secret'), 'rotated');
    await save(dialog);
    await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/notifications/c2')).toHaveLength(2));
    expect((await requestsTo(fetchMock, 'PUT /api/v1/notifications/c2')[1].clone().json()).webhook.signing_secret).toBe('rotated');
  });

  it('keeps the password and the signing secret out of every cache once the dialog closed', async () => {
    mockApi(routes([], { 'POST /api/v1/notifications': () => json({ id: 'c9' }, 201) }));
    const ctx = renderApp('/notifications');
    let dialog = await openNew();
    await fillEmail(dialog);
    await userEvent.type(within(dialog).getByLabelText('Username'), 'mailer');
    await userEvent.type(within(dialog).getByLabelText('Password'), 'smtp-pass-PW1');
    await save(dialog);
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    await waitFor(() => expect(secretPlaces('smtp-pass-PW1', ctx)).toEqual([]));

    dialog = await openNew();
    await userEvent.selectOptions(within(dialog).getByLabelText('Type'), 'webhook');
    await userEvent.type(within(dialog).getByLabelText('Name'), 'pager');
    await userEvent.type(within(dialog).getByLabelText('URL'), 'https://hooks.example.com/x');
    await userEvent.type(within(dialog).getByLabelText('Signing secret'), 'signing-SEC1');
    await save(dialog);
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    await waitFor(() => expect(secretPlaces('signing-SEC1', ctx)).toEqual([]));
  });

  it('shows a 422 at its field and keeps the input', async () => {
    mockApi(routes([], { 'POST /api/v1/notifications': () => problem(422, 'name: "ops" is already used') }));
    renderApp('/notifications');
    const dialog = await openNew();
    await fillEmail(dialog);
    await save(dialog);
    expect(await within(dialog).findByText('"ops" is already used')).toBeInTheDocument();
    expect(within(dialog).getByLabelText('Name')).toHaveValue('ops');
  });
});
