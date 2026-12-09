import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn } from '../../test/api.ts';
import { target } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

async function signIn(username = 'alice', password = 'correct horse') {
  await userEvent.type(await screen.findByLabelText('Username'), username);
  await userEvent.type(screen.getByLabelText('Password'), password);
  await userEvent.click(screen.getByRole('button', { name: 'Sign in' }));
}

describe('LoginPage', () => {
  it('says so when the password is wrong', async () => {
    mockApi({
      'GET /api/v1/setup/status': () => json({ needed: false }),
      'POST /api/v1/session': () => problem(401, 'invalid username or password'),
    });
    const { router } = renderApp('/login');
    await signIn('alice', 'wrong');
    expect(await screen.findByRole('alert')).toHaveTextContent('Wrong username or password.');
    expect(router.state.location.pathname).toBe('/login');
    // The username stays, the password is cleared.
    expect(screen.getByLabelText('Username')).toHaveValue('alice');
    expect(screen.getByLabelText('Password')).toHaveValue('');
  });

  it('goes to the page in next after signing in', async () => {
    const fetchMock = mockApi({
      ...signedIn('admin'),
      'POST /api/v1/session': () => json({ username: 'alice', role: 'admin' }),
    });
    const { router } = renderApp('/login?next=%2Fpolicies');
    await signIn();
    await waitFor(() => expect(router.state.location.pathname).toBe('/policies'));
    const [req] = requestsTo(fetchMock, 'POST /api/v1/session');
    expect(await req.clone().json()).toEqual({ username: 'alice', password: 'correct horse' });
  });

  it('shows the config file path on managed items right after signing in', async () => {
    let signedInNow = false;
    mockApi({
      'GET /api/v1/setup/status': () => json({ needed: false }),
      'POST /api/v1/session': () => {
        signedInNow = true;
        return json({ username: 'alice', role: 'admin' });
      },
      'GET /api/v1/session': () =>
        signedInNow ? json({ username: 'alice', role: 'admin', config_path: '/etc/hortix/hortix.yml' }) : problem(401, 'authentication required'),
      'GET /api/v1/status': () => json({ version: '1.2.3', agents_online: 1, agents_total: 2 }),
      'GET /api/v1/targets': () => json({ targets: [target({ managed: true })] }),
    });
    renderApp('/login?next=%2Ftargets');
    await signIn();
    expect(await screen.findByText('/etc/hortix/hortix.yml')).toBeInTheDocument();
    expect(screen.getByText(/Managed by config/)).toHaveTextContent('Managed by config · /etc/hortix/hortix.yml');
  });

  it('goes to the overview without next, and ignores a next that leaves the site', async () => {
    mockApi({ ...signedIn('admin'), 'POST /api/v1/session': () => json({ username: 'alice', role: 'admin' }) });
    const { router } = renderApp('/login?next=%2F%2Fevil.example');
    await signIn();
    await waitFor(() => expect(router.state.location.pathname).toBe('/'));
    expect(router.state.location.href).toBe('/');
  });

  it('asks for the TOTP code when the user has one', async () => {
    let attempts = 0;
    const fetchMock = mockApi({
      ...signedIn('admin'),
      'POST /api/v1/session': () => json({ username: 'alice', role: 'admin', totp_required: true, challenge: 'ch-1' }),
      'POST /api/v1/session/totp': () =>
        ++attempts === 1 ? problem(401, 'invalid code') : json({ username: 'alice', role: 'admin' }),
    });
    const { router } = renderApp('/login?next=%2Fagents');
    await signIn();

    const code = await screen.findByLabelText('Authenticator code');
    expect(screen.queryByLabelText('Password')).not.toBeInTheDocument();
    await userEvent.type(code, '000000');
    await userEvent.click(screen.getByRole('button', { name: 'Verify' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Wrong code.');
    expect(router.state.location.pathname).toBe('/login');

    await userEvent.clear(screen.getByLabelText('Authenticator code'));
    await userEvent.type(screen.getByLabelText('Authenticator code'), '123456');
    await userEvent.click(screen.getByRole('button', { name: 'Verify' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/agents'));

    const sent = requestsTo(fetchMock, 'POST /api/v1/session/totp');
    expect(await sent[1].clone().json()).toEqual({ challenge: 'ch-1', code: '123456' });
  });

  it('asks for the username and password before sending anything', async () => {
    const fetchMock = mockApi({ 'GET /api/v1/setup/status': () => json({ needed: false }) });
    renderApp('/login');
    await userEvent.click(await screen.findByRole('button', { name: 'Sign in' }));
    expect(await screen.findAllByText('Required.')).toHaveLength(2);
    expect(requestsTo(fetchMock, 'POST /api/v1/session')).toHaveLength(0);
  });

  it('asks for six digits before sending a code', async () => {
    const fetchMock = mockApi({
      'GET /api/v1/setup/status': () => json({ needed: false }),
      'POST /api/v1/session': () => json({ username: 'alice', role: 'admin', totp_required: true, challenge: 'ch-1' }),
    });
    renderApp('/login');
    await signIn();
    await userEvent.type(await screen.findByLabelText('Authenticator code'), '123');
    await userEvent.click(screen.getByRole('button', { name: 'Verify' }));
    expect(await screen.findByText('Enter the 6-digit code.')).toBeInTheDocument();
    expect(requestsTo(fetchMock, 'POST /api/v1/session/totp')).toHaveLength(0);
  });

  it.each([
    { retryAfter: '300', lang: 'en' as const, text: 'Too many wrong codes. Try again in 5 minutes.' },
    { retryAfter: '61', lang: 'en' as const, text: 'Too many wrong codes. Try again in 2 minutes.' },
    { retryAfter: '30', lang: 'en' as const, text: 'Too many wrong codes. Try again in 1 minute.' },
    { retryAfter: undefined, lang: 'en' as const, text: 'Too many wrong codes. Try again later.' },
    { retryAfter: '300', lang: 'de' as const, text: 'Zu viele falsche Codes. Versuchen Sie es in 5 Minuten erneut.' },
  ])('shows the lock of a 429 with the wait (Retry-After $retryAfter, $lang) and does not retry', async ({ retryAfter, lang, text }) => {
    const fetchMock = mockApi({
      'GET /api/v1/setup/status': () => json({ needed: false }),
      'POST /api/v1/session': () => json({ username: 'alice', role: 'admin', totp_required: true, challenge: 'ch-1' }),
      'POST /api/v1/session/totp': () =>
        problem(429, 'too many wrong codes; try again later', {}, retryAfter ? { 'Retry-After': retryAfter } : {}),
    });
    renderApp('/login', { lang });
    const de = lang === 'de';
    await userEvent.type(await screen.findByLabelText(de ? 'Benutzername' : 'Username'), 'alice');
    await userEvent.type(screen.getByLabelText(de ? 'Passwort' : 'Password'), 'correct horse');
    await userEvent.click(screen.getByRole('button', { name: de ? 'Anmelden' : 'Sign in' }));
    await userEvent.type(await screen.findByLabelText(de ? 'Authenticator-Code' : 'Authenticator code'), '123456');
    await userEvent.click(screen.getByRole('button', { name: de ? 'Prüfen' : 'Verify' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(text);
    expect(requestsTo(fetchMock, 'POST /api/v1/session/totp')).toHaveLength(1);
  });

  it('says so when the browser drops the session cookie after the password', async () => {
    const fetchMock = mockApi({
      'GET /api/v1/setup/status': () => json({ needed: false }),
      'POST /api/v1/session': () => json({ username: 'alice', role: 'admin' }),
      // The cookie was not kept (a Secure cookie on plain http).
      'GET /api/v1/session': () => problem(401, 'authentication required'),
    });
    const { router } = renderApp('/login?next=%2Fagents');
    await signIn();
    expect(await screen.findByRole('alert')).toHaveTextContent('Signed in, but the browser did not keep the session cookie.');
    expect(router.state.location.pathname).toBe('/login');
    expect(screen.getByLabelText('Password')).toBeInTheDocument();
    // One probe, no loop through the route guard.
    await waitFor(() => expect(requestsTo(fetchMock, 'GET /api/v1/session')).toHaveLength(1));
  });

  it('says so when the browser drops the session cookie after the TOTP code', async () => {
    mockApi({
      'GET /api/v1/setup/status': () => json({ needed: false }),
      'POST /api/v1/session': () => json({ username: 'alice', role: 'admin', totp_required: true, challenge: 'ch-1' }),
      'POST /api/v1/session/totp': () => json({ username: 'alice', role: 'admin' }),
      'GET /api/v1/session': () => problem(401, 'authentication required'),
    });
    const { router } = renderApp('/login', { lang: 'de' });
    await userEvent.type(await screen.findByLabelText('Benutzername'), 'alice');
    await userEvent.type(screen.getByLabelText('Passwort'), 'correct horse');
    await userEvent.click(screen.getByRole('button', { name: 'Anmelden' }));
    await userEvent.type(await screen.findByLabelText('Authenticator-Code'), '123456');
    await userEvent.click(screen.getByRole('button', { name: 'Prüfen' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Angemeldet, aber der Browser hat das Sitzungs-Cookie nicht behalten.');
    expect(router.state.location.pathname).toBe('/login');
    // Back on the password form: the challenge is spent.
    expect(screen.getByLabelText('Passwort')).toBeInTheDocument();
  });

  it('shows the busy message of a 429 on the password step', async () => {
    mockApi({
      'GET /api/v1/setup/status': () => json({ needed: false }),
      'POST /api/v1/session': () =>
        problem(429, 'too many password operations in progress; retry later', {}, { 'Retry-After': '5' }),
    });
    renderApp('/login');
    await signIn();
    expect(await screen.findByRole('alert')).toHaveTextContent('too many password operations in progress; retry later');
  });

  it('starts over when the challenge has expired', async () => {
    mockApi({
      'GET /api/v1/setup/status': () => json({ needed: false }),
      'POST /api/v1/session': () => json({ username: 'alice', role: 'admin', totp_required: true, challenge: 'ch-1' }),
      'POST /api/v1/session/totp': () => problem(401, 'invalid or expired challenge'),
    });
    renderApp('/login');
    await signIn();
    await userEvent.type(await screen.findByLabelText('Authenticator code'), '123456');
    await userEvent.click(screen.getByRole('button', { name: 'Verify' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('The sign-in has expired. Enter your password again.');
    expect(screen.getByLabelText('Password')).toBeInTheDocument();
  });
});
