import { describe, expect, it } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn } from '../../test/api.ts';
import { renderApp, tryLeave } from '../../test/render.tsx';
import { pressOutside } from '../../test/dialog.ts';
import { secretPlaces } from '../../test/secrets.ts';

const RECIPIENT = 'age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p';
const KEY = 'AGE-SECRET-KEY-1QQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQ';

// The 410 details of POST /encryption/reveal (internal/api/system.go).
const ALREADY_SHOWN = 'hub private key was already shown';
const NOT_KEPT = 'hub private key is not kept';

function routes(reveal: () => Response | Promise<Response>) {
  return {
    ...signedIn('admin'),
    'GET /api/v1/encryption/recipients': () => json({ recipients: [RECIPIENT] }),
    'POST /api/v1/encryption/reveal': reveal,
  };
}

async function reveal() {
  await userEvent.click(await screen.findByRole('button', { name: 'Show hub private key' }));
  const dialog = await screen.findByRole('dialog', { name: 'Hub private key' });
  expect(within(dialog).getByText(/shown only once/).closest('[data-slot="callout"]')).toHaveAttribute('data-tone', 'warning');
  await userEvent.click(within(dialog).getByRole('button', { name: 'Show the key' }));
  return dialog;
}

describe('EncryptionPage', () => {
  it('lists the recipients in mono, each with a copy button', async () => {
    mockApi(routes(() => json({ identity: KEY })));
    renderApp('/encryption');
    expect(await screen.findByRole('heading', { name: 'Encryption key' })).toBeInTheDocument();
    expect(await screen.findByText(RECIPIENT)).toHaveClass('font-mono');
    expect(screen.getByRole('button', { name: `Copy ${RECIPIENT}` })).toBeInTheDocument();
    expect(within(screen.getByRole('region', { name: 'Recipients' })).getByText(RECIPIENT)).toBeInTheDocument();
  });

  it('shows the key once, keeps it out of every cache and shows "already shown" the second time', async () => {
    let calls = 0;
    const fetchMock = mockApi(routes(() => (++calls === 1 ? json({ identity: KEY }) : problem(410, ALREADY_SHOWN))));
    const ctx = renderApp('/encryption');

    const dialog = await reveal();
    expect(await within(dialog).findByLabelText('Hub private key')).toHaveTextContent(KEY);
    expect(secretPlaces(KEY, ctx)).toEqual([]);

    await userEvent.click(within(dialog).getByRole('button', { name: 'I have stored the key' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Hub private key' })).not.toBeInTheDocument());
    expect(document.body.textContent).not.toContain(KEY);
    expect(secretPlaces(KEY, ctx)).toEqual([]);

    // Reopening asks again and never shows the old key.
    await userEvent.click(screen.getByRole('button', { name: 'Show hub private key' }));
    const again = await screen.findByRole('dialog', { name: 'Hub private key' });
    expect(document.body.textContent).not.toContain(KEY);
    await userEvent.click(within(again).getByRole('button', { name: 'Show the key' }));
    const gone = await within(again).findByText('The hub private key was already shown and cannot be shown again.');
    expect(gone.closest('[data-slot="callout"]')).toHaveAttribute('role', 'alert');
    expect(requestsTo(fetchMock, 'POST /api/v1/encryption/reveal')).toHaveLength(2);
  });

  it('keeps a shown key against Escape, a press outside and a route change', async () => {
    mockApi(routes(() => json({ identity: KEY })));
    const { router } = renderApp('/encryption');
    const dialog = await reveal();
    await within(dialog).findByLabelText('Hub private key');

    await userEvent.keyboard('{Escape}');
    await pressOutside();
    await tryLeave(router);

    expect(router.state.location.pathname).toBe('/encryption');
    expect(dialog).toBeInTheDocument();
    expect(within(dialog).queryByRole('button', { name: 'Close' })).not.toBeInTheDocument();
    expect(within(dialog).getByLabelText('Hub private key')).toHaveTextContent(KEY);
  });

  it('shows the key of a reveal that runs through Escape and a press outside', async () => {
    let answer!: () => void;
    mockApi(routes(() => new Promise<Response>((resolve) => (answer = () => resolve(json({ identity: KEY }))))));
    const { router } = renderApp('/encryption');
    const dialog = await reveal();
    await waitFor(() => expect(answer).toBeTypeOf('function'));

    await userEvent.keyboard('{Escape}');
    await pressOutside();
    await tryLeave(router);
    expect(router.state.location.pathname).toBe('/encryption');
    expect(dialog).toBeInTheDocument();
    expect(within(dialog).queryByRole('button', { name: 'Close' })).not.toBeInTheDocument();

    act(() => answer());
    expect(await within(dialog).findByLabelText('Hub private key')).toHaveTextContent(KEY);
  });

  it('says so when the hub does not keep its private key', async () => {
    mockApi(routes(() => problem(410, NOT_KEPT)));
    renderApp('/encryption');
    const dialog = await reveal();
    expect(await within(dialog).findByText(/does not keep its private key/)).toBeInTheDocument();
    expect(within(dialog).queryByLabelText('Hub private key')).not.toBeInTheDocument();
  });

  it('shows any other refusal as it is', async () => {
    mockApi(routes(() => problem(500, 'boom')));
    renderApp('/encryption');
    const dialog = await reveal();
    expect(await within(dialog).findByText('boom')).toBeInTheDocument();
  });
});
