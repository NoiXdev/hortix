import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo } from '../../test/api.ts';
import { renderApp } from '../../test/render.tsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

async function fill({ token = 'tok-123', username = 'alice', password = 'long enough pw', repeat = '' }: { token?: string; username?: string; password?: string; repeat?: string } = {}) {
  repeat ||= password;
  await userEvent.type(await screen.findByLabelText('Setup token'), token);
  await userEvent.type(screen.getByLabelText('Username'), username);
  await userEvent.type(screen.getByLabelText('Password'), password);
  await userEvent.type(screen.getByLabelText('Repeat password'), repeat);
  await userEvent.click(screen.getByRole('button', { name: 'Create admin' }));
}

describe('SetupPage', () => {
  it('creates the first admin and goes to the login page', async () => {
    let needed = true;
    const fetchMock = mockApi({
      'GET /api/v1/setup/status': () => json({ needed }),
      'POST /api/v1/setup': () => {
        needed = false;
        return new Response(null, { status: 204 });
      },
    });
    const { router } = renderApp('/setup');
    await fill();
    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    const [req] = requestsTo(fetchMock, 'POST /api/v1/setup');
    expect(await req.clone().json()).toEqual({ token: 'tok-123', username: 'alice', password: 'long enough pw' });
    expect(await screen.findByText('Admin created. Sign in to continue.')).toBeInTheDocument();
  });

  it('refuses a password under 10 characters without asking the server', async () => {
    const fetchMock = mockApi({ 'GET /api/v1/setup/status': () => json({ needed: true }) });
    renderApp('/setup');
    await fill({ password: 'short' });
    expect(await screen.findByText('At least 10 characters.')).toBeInTheDocument();
    expect(requestsTo(fetchMock, 'POST /api/v1/setup')).toHaveLength(0);
  });

  it('refuses passwords that do not match', async () => {
    const fetchMock = mockApi({ 'GET /api/v1/setup/status': () => json({ needed: true }) });
    renderApp('/setup');
    await fill({ password: 'long enough pw', repeat: 'long enough px' });
    expect(await screen.findByText('The passwords do not match.')).toBeInTheDocument();
    expect(requestsTo(fetchMock, 'POST /api/v1/setup')).toHaveLength(0);
  });

  it('requires the token and the username', async () => {
    mockApi({ 'GET /api/v1/setup/status': () => json({ needed: true }) });
    renderApp('/setup');
    await userEvent.click(await screen.findByRole('button', { name: 'Create admin' }));
    expect(await screen.findAllByText('Required.')).toHaveLength(2);
  });

  it('explains a wrong setup token', async () => {
    mockApi({
      'GET /api/v1/setup/status': () => json({ needed: true }),
      'POST /api/v1/setup': () => problem(403, 'invalid setup token'),
    });
    renderApp('/setup');
    await fill();
    expect(await screen.findByRole('alert')).toHaveTextContent('The setup token is not valid');
    // The form keeps its input.
    expect(screen.getByLabelText('Username')).toHaveValue('alice');
  });

  it('shows the server reason when it refuses the input', async () => {
    mockApi({
      'GET /api/v1/setup/status': () => json({ needed: true }),
      'POST /api/v1/setup': () => problem(422, 'invalid username'),
    });
    renderApp('/setup');
    await fill();
    expect(await screen.findByRole('alert')).toHaveTextContent('invalid username');
  });
});
