import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn, type MockHandler } from '../../test/api.ts';
import { user, type UserFixture } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';
import { chooseOption } from '../../test/select.ts';

const CONFIG = '/etc/hortix/hortix.yml';
const ALICE = user({ id: 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa', username: 'alice', role: 'admin' });
const BOB = user();
const CAROL = user({ id: 'cccccccc-cccc-4ccc-8ccc-cccccccccccc', username: 'carol', managed: true, totp_enabled: true });
const LAST_ADMIN = 'the last admin cannot be removed';
const NO_CONTENT = () => new Response(null, { status: 204 });

function routes(users: UserFixture[] = [ALICE, BOB], overrides: Record<string, MockHandler> = {}) {
  return {
    ...signedIn('admin', 'alice', CONFIG),
    'GET /api/v1/users': () => json({ users }),
    ...overrides,
  };
}

const rowOf = async (name: string) => (await screen.findByRole('cell', { name: new RegExp(`^${name}`) })).closest('tr') as HTMLElement;

async function openEdit(name: string) {
  await userEvent.click(within(await rowOf(name)).getByRole('button', { name: 'Edit' }));
  return screen.findByRole('dialog', { name: `Edit user ${name}` });
}

describe('UsersPage', () => {
  it('lists username, role, state and two-factor, and marks the signed-in user', async () => {
    mockApi(routes([ALICE, user({ disabled: true, totp_enabled: true })]));
    renderApp('/users');
    expect(await screen.findByRole('heading', { name: 'Users' })).toBeInTheDocument();
    const bob = await rowOf('bob');
    expect(within(bob).getByText('bob')).toHaveClass('font-mono');
    expect(within(bob).getByText('Viewer')).toBeInTheDocument();
    expect(within(bob).getByText('Disabled')).toBeInTheDocument();
    expect(within(bob).getByText('On')).toBeInTheDocument();
    const alice = await rowOf('alice');
    expect(within(alice).getByText('You')).toBeInTheDocument();
    expect(within(alice).getByText('Admin')).toBeInTheDocument();
    expect(within(alice).getByText('Active')).toBeInTheDocument();
    expect(within(alice).getByText('Off')).toBeInTheDocument();
  });

  it('keeps a managed user read-only, with the badge and only the two-factor reset', async () => {
    const fetchMock = mockApi(routes([ALICE, CAROL], { 'DELETE /api/v1/users/cccccccc-cccc-4ccc-8ccc-cccccccccccc/totp': NO_CONTENT }));
    renderApp('/users');
    const row = await rowOf('carol');
    expect(within(row).getByText(/Managed by config/)).toHaveTextContent(`Managed by config · ${CONFIG}`);
    expect(within(row).queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument();
    expect(within(row).queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument();
    expect(within(row).queryByRole('button', { name: 'Disable' })).not.toBeInTheDocument();

    // A lost authenticator is reset by another admin, managed or not.
    await userEvent.click(within(row).getByRole('button', { name: 'Reset two-factor' }));
    const confirm = await screen.findByRole('alertdialog', { name: 'Reset two-factor for carol?' });
    await userEvent.click(within(confirm).getByRole('button', { name: 'Reset two-factor' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'DELETE /api/v1/users/cccccccc-cccc-4ccc-8ccc-cccccccccccc/totp')).toHaveLength(1));
  });

  it('offers no two-factor reset for the signed-in user, who uses the account page', async () => {
    mockApi(routes([{ ...ALICE, totp_enabled: true }, BOB]));
    renderApp('/users');
    const row = await rowOf('alice');
    expect(within(row).getByRole('button', { name: 'Edit' })).toBeInTheDocument();
    expect(within(row).queryByRole('button', { name: 'Reset two-factor' })).not.toBeInTheDocument();
  });

  it('creates a user', async () => {
    const fetchMock = mockApi(routes([ALICE], { 'POST /api/v1/users': () => json(user({ username: 'dave' }), 201) }));
    renderApp('/users');
    await userEvent.click(await screen.findByRole('button', { name: 'New user' }));
    const dialog = await screen.findByRole('dialog', { name: 'New user' });
    expect(within(dialog).getByLabelText('Password')).toHaveAttribute('type', 'password');
    await userEvent.type(within(dialog).getByLabelText('Username'), 'dave');
    await userEvent.type(within(dialog).getByLabelText('Password'), 'long-enough-1');
    await chooseOption('Role', 'Admin', dialog);
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/users')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'POST /api/v1/users')[0].clone().json()).toEqual({ username: 'dave', password: 'long-enough-1', role: 'admin' });
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New user' })).not.toBeInTheDocument());
  });

  it('refuses a short password without a request', async () => {
    const fetchMock = mockApi(routes([ALICE]));
    renderApp('/users');
    await userEvent.click(await screen.findByRole('button', { name: 'New user' }));
    const dialog = await screen.findByRole('dialog', { name: 'New user' });
    await userEvent.type(within(dialog).getByLabelText('Username'), 'dave');
    await userEvent.type(within(dialog).getByLabelText('Password'), 'short');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByText('At least 10 characters.')).toBeInTheDocument();
    expect(requestsTo(fetchMock, 'POST /api/v1/users')).toHaveLength(0);
  });

  it('keeps the form input and names the field when the username is taken (409)', async () => {
    mockApi(routes([ALICE, BOB], { 'POST /api/v1/users': () => problem(409, 'username already exists') }));
    renderApp('/users');
    await userEvent.click(await screen.findByRole('button', { name: 'New user' }));
    const dialog = await screen.findByRole('dialog', { name: 'New user' });
    await userEvent.type(within(dialog).getByLabelText('Username'), 'bob');
    await userEvent.type(within(dialog).getByLabelText('Password'), 'long-enough-1');
    await chooseOption('Role', 'Admin', dialog);
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByText('username already exists')).toBeInTheDocument();
    expect(within(dialog).getByLabelText('Username')).toHaveValue('bob');
    expect(within(dialog).getByLabelText('Username')).toHaveAttribute('aria-invalid', 'true');
    expect(within(dialog).getByLabelText('Password')).toHaveValue('long-enough-1');
    expect(within(dialog).getByRole('combobox', { name: 'Role' })).toHaveTextContent('Admin');
  });

  it('shows why the last admin cannot be demoted and keeps the form input (409)', async () => {
    const other = user({ id: 'dddddddd-dddd-4ddd-8ddd-dddddddddddd', username: 'dora', role: 'admin' });
    mockApi(routes([ALICE, other], { [`PUT /api/v1/users/${other.id}`]: () => problem(409, LAST_ADMIN) }));
    renderApp('/users');
    const dialog = await openEdit('dora');
    await chooseOption('Role', 'Viewer', dialog);
    await userEvent.type(within(dialog).getByLabelText('New password'), 'long-enough-2');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(LAST_ADMIN);
    expect(screen.getByRole('dialog', { name: 'Edit user dora' })).toBe(dialog);
    expect(within(dialog).getByRole('combobox', { name: 'Role' })).toHaveTextContent('Viewer');
    expect(within(dialog).getByLabelText('New password')).toHaveValue('long-enough-2');
  });

  it('shows why the last admin cannot be deleted, in the dialog', async () => {
    const fetchMock = mockApi(routes([ALICE, BOB], { [`DELETE /api/v1/users/${BOB.id}`]: () => problem(409, LAST_ADMIN) }));
    renderApp('/users');
    await userEvent.click(within(await rowOf('bob')).getByRole('button', { name: 'Delete' }));
    const dialog = await screen.findByRole('dialog', { name: 'Delete user bob?' });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(LAST_ADMIN);
    expect(requestsTo(fetchMock, `DELETE /api/v1/users/${BOB.id}`)).toHaveLength(1);
    expect(screen.getByRole('dialog', { name: 'Delete user bob?' })).toBe(dialog);
  });

  it('shows why the last admin cannot be disabled', async () => {
    mockApi(routes([ALICE, BOB], { [`PUT /api/v1/users/${BOB.id}`]: () => problem(409, LAST_ADMIN) }));
    renderApp('/users');
    await userEvent.click(within(await rowOf('bob')).getByRole('button', { name: 'Disable' }));
    const confirm = await screen.findByRole('alertdialog', { name: 'Disable user bob?' });
    await userEvent.click(within(confirm).getByRole('button', { name: 'Disable' }));
    expect(await screen.findByText(LAST_ADMIN)).toBeInTheDocument();
  });

  it('edits the role and leaves an empty password out', async () => {
    const fetchMock = mockApi(routes([ALICE, BOB], { [`PUT /api/v1/users/${BOB.id}`]: NO_CONTENT }));
    renderApp('/users');
    const dialog = await openEdit('bob');
    expect(within(dialog).getByLabelText('New password')).toHaveValue('');
    expect(within(dialog).getByRole('combobox', { name: 'Role' })).toHaveTextContent('Viewer');
    await chooseOption('Role', 'Admin', dialog);
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(requestsTo(fetchMock, `PUT /api/v1/users/${BOB.id}`)).toHaveLength(1));
    expect(await requestsTo(fetchMock, `PUT /api/v1/users/${BOB.id}`)[0].clone().json()).toEqual({ role: 'admin' });
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Edit user bob' })).not.toBeInTheDocument());
  });

  it('disables and enables a user', async () => {
    const fetchMock = mockApi(routes([ALICE, BOB, user({ id: 'eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee', username: 'erin', disabled: true })], {
      [`PUT /api/v1/users/${BOB.id}`]: NO_CONTENT,
      'PUT /api/v1/users/eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee': NO_CONTENT,
    }));
    renderApp('/users');
    await userEvent.click(within(await rowOf('bob')).getByRole('button', { name: 'Disable' }));
    await userEvent.click(within(await screen.findByRole('alertdialog', { name: 'Disable user bob?' })).getByRole('button', { name: 'Disable' }));
    await waitFor(() => expect(requestsTo(fetchMock, `PUT /api/v1/users/${BOB.id}`)).toHaveLength(1));
    expect(await requestsTo(fetchMock, `PUT /api/v1/users/${BOB.id}`)[0].clone().json()).toEqual({ disabled: true });

    await userEvent.click(within(await rowOf('erin')).getByRole('button', { name: 'Enable' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/users/eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'PUT /api/v1/users/eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee')[0].clone().json()).toEqual({ disabled: false });
  });

  it('warns before editing the own account and goes to login once the hub ended the session', async () => {
    let signedOut = false;
    const fetchMock = mockApi(
      routes([ALICE, BOB], {
        'GET /api/v1/users': () => (signedOut ? problem(401, 'unauthorized') : json({ users: [ALICE, BOB] })),
        [`PUT /api/v1/users/${ALICE.id}`]: () => {
          signedOut = true;
          return NO_CONTENT();
        },
      }),
    );
    const { router } = renderApp('/users');
    const dialog = await openEdit('alice');
    expect(within(dialog).getByText(/signs you out/).closest('[data-slot="callout"]')).toHaveAttribute('data-tone', 'warning');
    await userEvent.type(within(dialog).getByLabelText('New password'), 'long-enough-3');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(router.state.location.search).toEqual({ next: '/users' });
    expect(await requestsTo(fetchMock, `PUT /api/v1/users/${ALICE.id}`)[0].clone().json()).toEqual({ password: 'long-enough-3' });
  });
});
