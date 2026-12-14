import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn } from '../../test/api.ts';
import { FINGERPRINT, sftpTarget, target } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';
import { secretPlaces } from '../../test/secrets.ts';
import { chooseOption } from '../../test/select.ts';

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

  it('links a field error to its input', async () => {
    mockApi(routes());
    renderApp('/targets');
    await userEvent.click(await screen.findByRole('button', { name: 'New target' }));
    const dialog = await screen.findByRole('dialog', { name: 'New target' });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    const name = within(dialog).getByLabelText('Name');
    await waitFor(() => expect(name).toHaveAttribute('aria-invalid', 'true'));
    expect(name).toHaveAttribute('data-slot', 'input');
    expect(name.closest('[data-slot="form-field"]')).not.toBeNull();
    expect(name).toHaveAccessibleDescription('Required.');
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

  describe('SFTP', () => {
    async function openNew() {
      await userEvent.click(await screen.findByRole('button', { name: 'New target' }));
      const dialog = await screen.findByRole('dialog', { name: 'New target' });
      await chooseOption('Type', 'SFTP', dialog);
      return dialog;
    }
    async function fill(dialog: HTMLElement, hostKey = FINGERPRINT) {
      await userEvent.type(within(dialog).getByLabelText('Name'), 'nas');
      await userEvent.type(within(dialog).getByLabelText('Host'), 'nas.lan');
      await userEvent.type(within(dialog).getByLabelText('User'), 'backup');
      await userEvent.type(within(dialog).getByLabelText('Path'), '/srv/hortix');
      await userEvent.type(within(dialog).getByLabelText('Host key fingerprint'), hostKey);
      await userEvent.type(within(dialog).getByLabelText('Private key'), 'KEY-LINE-1');
    }

    it('creates an SFTP target with port 22 by default', async () => {
      const fetchMock = mockApi(routes({ 'POST /api/v1/targets': () => json({ id: 't2' }, 201) }));
      renderApp('/targets');
      const dialog = await openNew();
      expect(within(dialog).getByLabelText('Port')).toHaveValue('22');
      expect(within(dialog).queryByLabelText('Bucket')).not.toBeInTheDocument();
      await fill(dialog);
      await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/targets')).toHaveLength(1));
      const body = await requestsTo(fetchMock, 'POST /api/v1/targets')[0].clone().json();
      expect(body).toEqual({
        name: 'nas',
        type: 'sftp',
        sftp: { host: 'nas.lan', port: 22, user: 'backup', path: '/srv/hortix', host_key: FINGERPRINT, private_key: 'KEY-LINE-1' },
      });
    });

    it('rejects a malformed fingerprint at its field', async () => {
      const fetchMock = mockApi(routes({ 'POST /api/v1/targets': () => json({ id: 't2' }, 201) }));
      renderApp('/targets');
      const dialog = await openNew();
      await fill(dialog, 'SHA256:short');
      await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
      expect(await within(dialog).findByText(/SHA256 fingerprint/)).toBeInTheDocument();
      expect(requestsTo(fetchMock, 'POST /api/v1/targets')).toHaveLength(0);
    });

    it('edits with an empty key: sends type sftp and omits private_key', async () => {
      const fetchMock = mockApi(
        routes({ 'GET /api/v1/targets': () => json({ targets: [sftpTarget()] }), 'PUT /api/v1/targets/t2': () => new Response(null, { status: 204 }) }),
      );
      renderApp('/targets');
      const row = (await screen.findByRole('cell', { name: 'nas' })).closest('tr') as HTMLElement;
      await userEvent.click(within(row).getByRole('button', { name: 'Edit' }));
      const dialog = await screen.findByRole('dialog', { name: /Edit target/ });
      expect(within(dialog).getByLabelText('Private key')).toHaveValue('');
      expect(within(dialog).getByText(/is set/)).toBeInTheDocument();
      expect(within(dialog).getByLabelText('Host')).toHaveValue('nas.lan');
      expect(within(dialog).getByLabelText('Port')).toHaveValue('2222');
      await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/targets/t2')).toHaveLength(1));
      const body = await requestsTo(fetchMock, 'PUT /api/v1/targets/t2')[0].clone().json();
      expect(body.type).toBe('sftp');
      expect(body).not.toHaveProperty('s3');
      expect(body.sftp).toEqual({ host: 'nas.lan', port: 2222, user: 'backup', path: '/srv/hortix', host_key: FINGERPRINT });
    });

    it('masks the private key textarea and shows its hint', async () => {
      mockApi(routes());
      renderApp('/targets');
      const dialog = await openNew();
      const key = within(dialog).getByLabelText('Private key');
      expect(key.tagName).toBe('TEXTAREA');
      expect(key).toHaveClass('[-webkit-text-security:disc]');
      expect(within(dialog).getByText(/An unencrypted OpenSSH or PEM private key\./)).toBeInTheDocument();
    });

    it('edits with a newly typed key: sends sftp.private_key', async () => {
      const fetchMock = mockApi(
        routes({ 'GET /api/v1/targets': () => json({ targets: [sftpTarget()] }), 'PUT /api/v1/targets/t2': () => new Response(null, { status: 204 }) }),
      );
      renderApp('/targets');
      const row = (await screen.findByRole('cell', { name: 'nas' })).closest('tr') as HTMLElement;
      await userEvent.click(within(row).getByRole('button', { name: 'Edit' }));
      const dialog = await screen.findByRole('dialog', { name: /Edit target/ });
      await userEvent.type(within(dialog).getByLabelText('Private key'), 'NEW-KEY');
      await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/targets/t2')).toHaveLength(1));
      const body = await requestsTo(fetchMock, 'PUT /api/v1/targets/t2')[0].clone().json();
      expect(body.sftp.private_key).toBe('NEW-KEY');
    });

    it('does not offer a type choice on edit', async () => {
      mockApi(routes());
      renderApp('/targets');
      const dialog = await openEdit();
      expect(within(dialog).queryByRole('combobox')).not.toBeInTheDocument();
      expect(within(dialog).getByText('S3')).toBeInTheDocument();
    });

    it('drops the typed private key from the mutation cache once the dialog closed', async () => {
      mockApi(routes({ 'POST /api/v1/targets': () => json({ id: 't2' }, 201) }));
      const ctx = renderApp('/targets');
      const dialog = await openNew();
      await fill(dialog);
      await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New target' })).not.toBeInTheDocument());
      await waitFor(() => expect(secretPlaces('KEY-LINE-1', ctx)).toEqual([]));
    });

    it('puts a 422 on sftp.host_key at the fingerprint field', async () => {
      mockApi(routes({ 'POST /api/v1/targets': () => problem(422, 'sftp.host_key: host key refused') }));
      renderApp('/targets');
      const dialog = await openNew();
      await fill(dialog);
      await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
      const message = await within(dialog).findByText('host key refused');
      expect(message).toBeInTheDocument();
      expect(within(dialog).getByLabelText('Host key fingerprint')).toHaveAttribute('aria-invalid', 'true');
      expect(within(dialog).queryByText('sftp.host_key: host key refused')).not.toBeInTheDocument();
    });
  });
});
