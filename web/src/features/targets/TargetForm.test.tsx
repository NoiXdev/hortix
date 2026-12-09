import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn } from '../../test/api.ts';
import { target } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';
import { secretPlaces } from '../../test/secrets.ts';

function routes(overrides = {}) {
  return {
    ...signedIn('admin'),
    'GET /api/v1/targets': () => json({ targets: [target()] }),
    ...overrides,
  };
}

async function openEdit() {
  const row = (await screen.findByRole('cell', { name: /offsite/ })).closest('tr') as HTMLElement;
  await userEvent.click(within(row).getByRole('button', { name: 'Edit' }));
  return screen.findByRole('dialog', { name: /Edit target/ });
}

describe('TargetForm', () => {
  it('leaves the secrets empty on edit, shows they are set and omits them from the PUT body', async () => {
    const fetchMock = mockApi(routes({ 'PUT /api/v1/targets/t1': () => new Response(null, { status: 204 }) }));
    renderApp('/targets');
    const dialog = await openEdit();
    const access = within(dialog).getByLabelText('Access key');
    const secret = within(dialog).getByLabelText('Secret key');
    expect(access).toHaveValue('');
    expect(secret).toHaveValue('');
    expect(access).toHaveAttribute('type', 'password');
    expect(within(dialog).getAllByText(/is set/)).toHaveLength(2);
    expect(within(dialog).getByLabelText('Bucket')).toHaveValue('backups');

    const name = within(dialog).getByLabelText('Name');
    await userEvent.clear(name);
    await userEvent.type(name, 'offsite-2');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/targets/t1')).toHaveLength(1));
    const body = await requestsTo(fetchMock, 'PUT /api/v1/targets/t1')[0].clone().json();
    expect(body.name).toBe('offsite-2');
    expect(body.s3).toMatchObject({ bucket: 'backups', endpoint: 'https://s3.example.com', path_style: true });
    expect(body.s3).not.toHaveProperty('access_key');
    expect(body.s3).not.toHaveProperty('secret_key');
    await waitFor(() => expect(screen.queryByRole('dialog', { name: /Edit target/ })).not.toBeInTheDocument());
  });

  it('sends a secret that was typed', async () => {
    const fetchMock = mockApi(routes({ 'PUT /api/v1/targets/t1': () => new Response(null, { status: 204 }) }));
    renderApp('/targets');
    const dialog = await openEdit();
    await userEvent.type(within(dialog).getByLabelText('Secret key'), 'new-secret');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/targets/t1')).toHaveLength(1));
    const body = await requestsTo(fetchMock, 'PUT /api/v1/targets/t1')[0].clone().json();
    expect(body.s3.secret_key).toBe('new-secret');
    expect(body.s3).not.toHaveProperty('access_key');
  });

  it('creates a target and requires both keys', async () => {
    const fetchMock = mockApi(routes({ 'POST /api/v1/targets': () => json({ id: 't2' }, 201) }));
    renderApp('/targets');
    await userEvent.click(await screen.findByRole('button', { name: 'New target' }));
    const dialog = await screen.findByRole('dialog', { name: 'New target' });
    await userEvent.type(within(dialog).getByLabelText('Name'), 'second');
    await userEvent.type(within(dialog).getByLabelText('Bucket'), 'b2');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findAllByText('Required.')).toHaveLength(2);
    expect(requestsTo(fetchMock, 'POST /api/v1/targets')).toHaveLength(0);

    await userEvent.type(within(dialog).getByLabelText('Access key'), 'AK');
    await userEvent.type(within(dialog).getByLabelText('Secret key'), 'SK');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/targets')).toHaveLength(1));
    const body = await requestsTo(fetchMock, 'POST /api/v1/targets')[0].clone().json();
    expect(body).toMatchObject({ name: 'second', type: 's3', s3: { bucket: 'b2', access_key: 'AK', secret_key: 'SK' } });
  });

  it('drops the typed keys from the mutation cache once the dialog closed', async () => {
    mockApi(routes({ 'POST /api/v1/targets': () => json({ id: 't2' }, 201) }));
    const ctx = renderApp('/targets');
    await userEvent.click(await screen.findByRole('button', { name: 'New target' }));
    const dialog = await screen.findByRole('dialog', { name: 'New target' });
    await userEvent.type(within(dialog).getByLabelText('Name'), 'second');
    await userEvent.type(within(dialog).getByLabelText('Bucket'), 'b2');
    await userEvent.type(within(dialog).getByLabelText('Access key'), 'access-key-AK1');
    await userEvent.type(within(dialog).getByLabelText('Secret key'), 'secret-key-SK1');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New target' })).not.toBeInTheDocument());
    await waitFor(() => expect(secretPlaces('secret-key-SK1', ctx)).toEqual([]));
    expect(secretPlaces('access-key-AK1', ctx)).toEqual([]);
  });

  it('keeps the input and shows the refusal at its field', async () => {
    mockApi(routes({ 'PUT /api/v1/targets/t1': () => problem(422, 'name: "offsite-2" is already used') }));
    renderApp('/targets');
    const dialog = await openEdit();
    const name = within(dialog).getByLabelText('Name');
    await userEvent.clear(name);
    await userEvent.type(name, 'offsite-2');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByText('"offsite-2" is already used')).toBeInTheDocument();
    expect(within(dialog).getByLabelText('Name')).toHaveValue('offsite-2');
  });

  it('shows a banner for a refusal that names no rendered field, next to the field one', async () => {
    mockApi(routes({ 'PUT /api/v1/targets/t1': () => problem(422, 'name: required; type: unknown type "x"') }));
    renderApp('/targets');
    const dialog = await openEdit();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByText('name: required; type: unknown type "x"')).toBeInTheDocument();
    expect(within(dialog).getByText('required')).toBeInTheDocument();
    expect(within(dialog).getByLabelText('Bucket')).toHaveValue('backups');
  });

  it('shows a banner for a 422 that is not about a field', async () => {
    mockApi(routes({ 'PUT /api/v1/targets/t1': () => problem(422, 'invalid: x') }));
    renderApp('/targets');
    const dialog = await openEdit();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByText('invalid: x')).toBeInTheDocument();
  });
});
