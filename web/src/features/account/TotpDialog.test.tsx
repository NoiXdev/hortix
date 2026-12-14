import { describe, expect, it } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn, type MockHandler } from '../../test/api.ts';
import { renderApp } from '../../test/render.tsx';
import { pressOutside } from '../../test/dialog.ts';
import { secretPlaces } from '../../test/secrets.ts';

const SECRET = 'JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP';
const URL_ = `otpauth://totp/Hortix:victor?algorithm=SHA1&digits=6&issuer=Hortix&period=30&secret=${SECRET}`;
const NO_CONTENT = () => new Response(null, { status: 204 });

/** The routes of a signed-in viewer whose TOTP state the session reports;
 *  `state.enabled` flips it, as the hub would after a confirm or disable. */
function routes(state: { enabled: boolean }, overrides: Record<string, MockHandler> = {}) {
  return {
    ...signedIn('viewer'),
    'GET /api/v1/session': () => json({ username: 'victor', role: 'viewer', ...(state.enabled ? { totp_enabled: true } : {}) }),
    'POST /api/v1/session/totp/setup': () => json({ secret: SECRET, otpauth_url: URL_ }),
    ...overrides,
  };
}

async function openSetup() {
  const card = await screen.findByRole('region', { name: 'Two-factor authentication' });
  await userEvent.click(within(card).getByRole('button', { name: 'Enable' }));
  const dialog = await screen.findByRole('dialog', { name: 'Set up two-factor authentication' });
  await within(dialog).findByLabelText('Secret');
  return dialog;
}

async function confirmWith(dialog: HTMLElement, password: string, code: string) {
  await userEvent.type(within(dialog).getByLabelText('Password'), password);
  await userEvent.type(within(dialog).getByLabelText('Code from the app'), code);
  await userEvent.click(within(dialog).getByRole('button', { name: 'Enable' }));
}

describe('TotpDialog', () => {
  it('renders the QR code locally and shows the secret as text', async () => {
    mockApi(routes({ enabled: false }));
    renderApp('/account');
    const dialog = await openSetup();
    const qr = within(dialog).getByRole('img', { name: 'QR code for the authenticator app' });
    expect(qr.tagName.toLowerCase()).toBe('svg');
    expect(qr.querySelector('path')).not.toBeNull();
    expect(within(dialog).getByLabelText('Secret')).toHaveTextContent(SECRET);
    expect(within(dialog).getByText(SECRET)).toHaveClass('font-mono');
    // Drawn in place as SVG: no <img> that would load anything.
    expect(dialog.querySelector('img')).toBeNull();
  });

  it('keeps the secret out of every cache, storage and the URL, and draws a new one after reopening', async () => {
    mockApi(routes({ enabled: false }));
    const ctx = renderApp('/account');
    const dialog = await openSetup();
    expect(secretPlaces(SECRET, ctx)).toEqual([]);

    await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Set up two-factor authentication' })).not.toBeInTheDocument());
    expect(document.body.textContent).not.toContain(SECRET);
    expect(secretPlaces(SECRET, ctx)).toEqual([]);

    const fetchMock = mockApi(routes({ enabled: false }, { 'POST /api/v1/session/totp/setup': () => json({ secret: 'NEWSECRET234567A', otpauth_url: 'otpauth://totp/x?secret=NEWSECRET234567A' }) }));
    await openSetup();
    expect(requestsTo(fetchMock, 'POST /api/v1/session/totp/setup')).toHaveLength(1);
    expect(document.body.textContent).not.toContain(SECRET);
  });

  it('keeps the dialog open and the secret shown when the code is wrong', async () => {
    mockApi(routes({ enabled: false }, { 'POST /api/v1/session/totp/confirm': () => problem(422, 'invalid code') }));
    renderApp('/account');
    const dialog = await openSetup();
    await confirmWith(dialog, 'victor-password', '123456');
    expect(await within(dialog).findByText(/Wrong code/)).toBeInTheDocument();
    expect(screen.getByRole('dialog', { name: 'Set up two-factor authentication' })).toBe(dialog);
    expect(within(dialog).getByLabelText('Secret')).toHaveTextContent(SECRET);
    expect(within(dialog).getByLabelText('Code from the app')).toHaveAttribute('aria-invalid', 'true');
    expect(within(dialog).getByLabelText('Password')).toHaveValue('victor-password');
  });

  it('says when the password is wrong', async () => {
    mockApi(routes({ enabled: false }, { 'POST /api/v1/session/totp/confirm': () => problem(403, 'current password is wrong') }));
    renderApp('/account');
    const dialog = await openSetup();
    await confirmWith(dialog, 'wrong', '123456');
    expect(await within(dialog).findByText('The password is wrong.')).toBeInTheDocument();
    expect(within(dialog).getByLabelText('Password')).toHaveAttribute('aria-invalid', 'true');
  });

  it('refuses a code that is not six digits without a request', async () => {
    const fetchMock = mockApi(routes({ enabled: false }));
    renderApp('/account');
    const dialog = await openSetup();
    await confirmWith(dialog, 'victor-password', '12ab');
    expect(await within(dialog).findByText('Enter the 6-digit code.')).toBeInTheDocument();
    expect(requestsTo(fetchMock, 'POST /api/v1/session/totp/confirm')).toHaveLength(0);
  });

  it('enables TOTP with the password and the code, then refetches the session', async () => {
    const state = { enabled: false };
    const fetchMock = mockApi(
      routes(state, {
        'POST /api/v1/session/totp/confirm': () => {
          state.enabled = true;
          return NO_CONTENT();
        },
      }),
    );
    const ctx = renderApp('/account');
    const dialog = await openSetup();
    const sessionsBefore = requestsTo(fetchMock, 'GET /api/v1/session').length;
    await confirmWith(dialog, 'victor-password', '123456');

    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/session/totp/confirm')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'POST /api/v1/session/totp/confirm')[0].clone().json()).toEqual({ password: 'victor-password', code: '123456' });
    await waitFor(() => expect(requestsTo(fetchMock, 'GET /api/v1/session').length).toBeGreaterThan(sessionsBefore));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Set up two-factor authentication' })).not.toBeInTheDocument());
    const card = screen.getByRole('region', { name: 'Two-factor authentication' });
    expect(await within(card).findByText(/^Enabled/)).toBeInTheDocument();
    expect(within(card).getByRole('button', { name: 'Disable' })).toBeInTheDocument();
    expect(document.body.textContent).not.toContain(SECRET);
    expect(secretPlaces(SECRET, ctx)).toEqual([]);
  });

  it('keeps the dialog while the confirmation runs', async () => {
    let answer!: () => void;
    mockApi(
      routes({ enabled: false }, {
        'POST /api/v1/session/totp/confirm': () =>
          new Promise<Response>((resolve) => {
            answer = () => resolve(NO_CONTENT());
          }),
      }),
    );
    renderApp('/account');
    const dialog = await openSetup();
    await confirmWith(dialog, 'victor-password', '123456');
    await waitFor(() => expect(answer).toBeTypeOf('function'));
    await userEvent.keyboard('{Escape}');
    await pressOutside();
    expect(dialog).toBeInTheDocument();
    expect(within(dialog).queryByRole('button', { name: 'Close' })).not.toBeInTheDocument();
    act(() => answer());
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Set up two-factor authentication' })).not.toBeInTheDocument());
  });

  it('shows the refusal of the setup with a retry', async () => {
    mockApi(routes({ enabled: false }, { 'POST /api/v1/session/totp/setup': () => problem(500, 'setup broke') }));
    renderApp('/account');
    const card = await screen.findByRole('region', { name: 'Two-factor authentication' });
    await userEvent.click(within(card).getByRole('button', { name: 'Enable' }));
    const dialog = await screen.findByRole('dialog', { name: 'Set up two-factor authentication' });
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('setup broke');
    expect(within(dialog).getByRole('button', { name: 'Try again' })).toBeInTheDocument();
  });

  it('refetches the session and offers no retry when TOTP was enabled elsewhere (409)', async () => {
    const state = { enabled: false };
    const fetchMock = mockApi(
      routes(state, {
        'POST /api/v1/session/totp/setup': () => {
          state.enabled = true; // as if enabled in another tab
          return problem(409, 'TOTP is already enabled; disable it first');
        },
      }),
    );
    renderApp('/account');
    const card = await screen.findByRole('region', { name: 'Two-factor authentication' });
    const sessionsBefore = requestsTo(fetchMock, 'GET /api/v1/session').length;
    await userEvent.click(within(card).getByRole('button', { name: 'Enable' }));
    const dialog = await screen.findByRole('dialog', { name: 'Set up two-factor authentication' });
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('TOTP is already enabled; disable it first');
    expect(within(dialog).queryByRole('button', { name: 'Try again' })).not.toBeInTheDocument();
    await waitFor(() => expect(requestsTo(fetchMock, 'GET /api/v1/session').length).toBeGreaterThan(sessionsBefore));
    // The dialog's own button, not Brix's close cross (also named "Close").
    await userEvent.click(within(dialog).getByText('Close', { selector: 'button' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Set up two-factor authentication' })).not.toBeInTheDocument());
    expect(await within(card).findByText(/^Enabled/)).toBeInTheDocument();
  });

  it('disables TOTP with the password and refetches the session', async () => {
    const state = { enabled: true };
    const fetchMock = mockApi(
      routes(state, {
        'DELETE /api/v1/session/totp': async (req) => {
          if ((await req.clone().json()).password !== 'victor-password') return problem(403, 'current password is wrong');
          state.enabled = false;
          return NO_CONTENT();
        },
      }),
    );
    renderApp('/account');
    const card = await screen.findByRole('region', { name: 'Two-factor authentication' });
    await userEvent.click(await within(card).findByRole('button', { name: 'Disable' }));
    const dialog = await screen.findByRole('dialog', { name: 'Disable two-factor authentication' });
    await userEvent.type(within(dialog).getByLabelText('Password'), 'wrong');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Disable' }));
    expect(await within(dialog).findByText('The password is wrong.')).toBeInTheDocument();

    const password = within(dialog).getByLabelText('Password');
    await userEvent.clear(password);
    await userEvent.type(password, 'victor-password');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Disable' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Disable two-factor authentication' })).not.toBeInTheDocument());
    expect(requestsTo(fetchMock, 'DELETE /api/v1/session/totp')).toHaveLength(2);
    expect(await within(card).findByText(/^Not enabled/)).toBeInTheDocument();
    expect(within(card).getByRole('button', { name: 'Enable' })).toBeInTheDocument();
  });
});
