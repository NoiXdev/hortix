import { describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn } from '../../test/api.ts';
import { renderApp } from '../../test/render.tsx';

const HUB = 'age1hubhubhubhubhubhubhubhubhubhubhubhubhubhubhubhubhubhubhubhubhubhub';
const CFG = 'age1cfgcfgcfgcfgcfgcfgcfgcfgcfgcfgcfgcfgcfgcfgcfgcfgcfgcfgcfgcfgcfgcfg';
const OWN = 'age1ownownownownownownownownownownownownownownownownownownownownownownown';
const NEW = 'age1newnewnewnewnewnewnewnewnewnewnewnewnewnewnewnewnewnewnewnewnewnewnew';

const detail = {
  id: 'a-web',
  name: 'web-1',
  version: '1.4.2',
  online: true,
  revoked: false,
  last_seen_at: '2026-12-09T10:00:00Z',
  created_at: '2026-12-01T10:00:00Z',
  timezone: 'Europe/Berlin',
  orphans: null,
  encryption: {
    hub_wide: [HUB],
    keys: [
      { recipient: CFG, managed: true },
      { recipient: OWN, managed: false },
    ],
    problem: '',
  },
};

function routes(role: 'admin' | 'viewer', encryption = detail.encryption, overrides = {}) {
  return {
    ...signedIn(role),
    'GET /api/v1/agents/a-web': () => json({ ...detail, encryption }),
    'GET /api/v1/jobs': () => json({ jobs: [] }),
    ...overrides,
  };
}

async function card() {
  return within(await screen.findByRole('region', { name: 'Encryption keys' }));
}

describe('EncryptionKeysCard', () => {
  it('lists the hub-wide keys as read-only and shows the help text', async () => {
    mockApi(routes('viewer'));
    renderApp('/agents/a-web');
    const c = await card();
    expect(c.getByText(/Archives of this host are encrypted to these keys as well as the hub's keys\. Archives made before a change keep the keys they were made with\./)).toBeInTheDocument();
    expect(c.getByText('All hosts')).toBeInTheDocument();
    expect(c.getByText(HUB)).toBeInTheDocument();
  });

  it('marks config keys as managed without a remove button and lets a viewer only read', async () => {
    mockApi(routes('viewer'));
    renderApp('/agents/a-web');
    const c = await card();
    expect(c.getByText(CFG)).toBeInTheDocument();
    expect(c.getByText(OWN)).toBeInTheDocument();
    expect(c.getByText('Managed by config')).toBeInTheDocument();
    expect(c.queryByRole('button')).not.toBeInTheDocument();
    expect(c.queryByRole('textbox')).not.toBeInTheDocument();
  });

  it('gives an admin no remove button on a managed key but one on an own key', async () => {
    mockApi(routes('admin'));
    renderApp('/agents/a-web');
    const c = await card();
    expect(c.getAllByRole('button', { name: 'Remove' })).toHaveLength(1);
    expect(c.getByRole('button', { name: 'Remove' }).closest('li')).toHaveTextContent(OWN);
  });

  it('adds keys, one per line, and sends the own keys only', async () => {
    const fetchMock = mockApi(routes('admin', detail.encryption, { 'PUT /api/v1/agents/a-web/recipients': () => new Response(null, { status: 204 }) }));
    renderApp('/agents/a-web');
    const c = await card();
    await userEvent.type(c.getByRole('textbox', { name: 'Add keys' }), `${NEW}\n`);
    await userEvent.click(c.getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/agents/a-web/recipients')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'PUT /api/v1/agents/a-web/recipients')[0].clone().json()).toEqual({ recipients: [OWN, NEW] });
  });

  it('removes an own key and sends the rest', async () => {
    const fetchMock = mockApi(routes('admin', detail.encryption, { 'PUT /api/v1/agents/a-web/recipients': () => new Response(null, { status: 204 }) }));
    renderApp('/agents/a-web');
    const c = await card();
    await userEvent.click(c.getByRole('button', { name: 'Remove' }));
    await userEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/agents/a-web/recipients')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'PUT /api/v1/agents/a-web/recipients')[0].clone().json()).toEqual({ recipients: [] });
  });

  it('does not remove a key when the confirmation is cancelled', async () => {
    const fetchMock = mockApi(routes('admin', detail.encryption, { 'PUT /api/v1/agents/a-web/recipients': () => new Response(null, { status: 204 }) }));
    renderApp('/agents/a-web');
    const c = await card();
    await userEvent.click(c.getByRole('button', { name: 'Remove' }));
    await userEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument());
    expect(requestsTo(fetchMock, 'PUT /api/v1/agents/a-web/recipients')).toHaveLength(0);
  });

  it('skips pasted keys that are already listed', async () => {
    const fetchMock = mockApi(routes('admin', detail.encryption, { 'PUT /api/v1/agents/a-web/recipients': () => new Response(null, { status: 204 }) }));
    renderApp('/agents/a-web');
    const c = await card();
    await userEvent.type(c.getByRole('textbox', { name: 'Add keys' }), `${HUB}\n${CFG}\n${OWN}\n${NEW}\n${NEW}`);
    await userEvent.click(c.getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/agents/a-web/recipients')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'PUT /api/v1/agents/a-web/recipients')[0].clone().json()).toEqual({ recipients: [OWN, NEW] });
  });

  it.each([
    ['huma errors[]', () => problem(422, 'validation failed', { errors: [{ location: 'body.recipients[2]', message: 'not an age recipient' }] })],
    ['detail only', () => problem(422, 'recipients[2]: not an age recipient')],
  ])('points a refusal (%s) at the pasted line and keeps the input', async (_name, answer) => {
    mockApi(routes('admin', detail.encryption, { 'PUT /api/v1/agents/a-web/recipients': answer }));
    renderApp('/agents/a-web');
    const c = await card();
    await userEvent.type(c.getByRole('textbox', { name: 'Add keys' }), `${NEW}\nnonsense`);
    await userEvent.click(c.getByRole('button', { name: 'Add' }));
    // Sent: [OWN, NEW, nonsense]; index 2 is the second pasted line.
    expect(await c.findByText('Line 2: not an age recipient')).toBeInTheDocument();
    expect(c.queryByText(/recipients\[/)).not.toBeInTheDocument();
    expect(c.getByRole('textbox', { name: 'Add keys' })).toHaveValue(`${NEW}\nnonsense`);
  });

  it('names the textarea line when blank lines and a duplicate come before the bad key', async () => {
    mockApi(routes('admin', detail.encryption, { 'PUT /api/v1/agents/a-web/recipients': () => problem(422, 'recipients[1]: not an age recipient') }));
    renderApp('/agents/a-web');
    const c = await card();
    // Sent: [OWN, nonsense]; nonsense stands on textarea line 3.
    await userEvent.type(c.getByRole('textbox', { name: 'Add keys' }), `\n${OWN}\nnonsense`);
    await userEvent.click(c.getByRole('button', { name: 'Add' }));
    expect(await c.findByText('Line 3: not an age recipient')).toBeInTheDocument();
  });

  it('names the line of the first key before a duplicate of a pasted key', async () => {
    mockApi(routes('admin', detail.encryption, { 'PUT /api/v1/agents/a-web/recipients': () => problem(422, 'recipients[2]: not an age recipient') }));
    renderApp('/agents/a-web');
    const c = await card();
    // Sent: [OWN, NEW, nonsense]; the second NEW is dropped, nonsense is on line 3.
    await userEvent.type(c.getByRole('textbox', { name: 'Add keys' }), `${NEW}\n${NEW}\nnonsense`);
    await userEvent.click(c.getByRole('button', { name: 'Add' }));
    expect(await c.findByText('Line 3: not an age recipient')).toBeInTheDocument();
  });

  it('keeps the shown line number when the textarea is edited after a refusal', async () => {
    mockApi(routes('admin', detail.encryption, { 'PUT /api/v1/agents/a-web/recipients': () => problem(422, 'recipients[1]: not an age recipient') }));
    renderApp('/agents/a-web');
    const c = await card();
    const box = c.getByRole('textbox', { name: 'Add keys' });
    await userEvent.type(box, 'nonsense');
    await userEvent.click(c.getByRole('button', { name: 'Add' }));
    expect(await c.findByText('Line 1: not an age recipient')).toBeInTheDocument();
    await userEvent.type(box, '{Control>}a{/Control}x\n\ny', { initialSelectionStart: 0, initialSelectionEnd: 8 });
    expect(c.getByText('Line 1: not an age recipient')).toBeInTheDocument();
  });

  it('lists a key that is both in the config file and an own key twice without a key clash', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {});
    try {
      mockApi(routes('admin', { ...detail.encryption, keys: [{ recipient: CFG, managed: true }, { recipient: CFG, managed: false }] }));
      renderApp('/agents/a-web');
      const c = await card();
      expect(c.getAllByText(CFG)).toHaveLength(2);
      expect(error.mock.calls.flat().join(' ')).not.toMatch(/same key/);
    } finally {
      error.mockRestore();
    }
  });

  it('keeps a refusal on its line when a later Add sends nothing', async () => {
    const fetchMock = mockApi(routes('admin', detail.encryption, { 'PUT /api/v1/agents/a-web/recipients': () => problem(422, 'recipients[1]: not an age recipient') }));
    renderApp('/agents/a-web');
    const c = await card();
    const box = c.getByRole('textbox', { name: 'Add keys' });
    await userEvent.type(box, 'nonsense');
    await userEvent.click(c.getByRole('button', { name: 'Add' }));
    expect(await c.findByText('Line 1: not an age recipient')).toBeInTheDocument();
    // Only an already listed key: nothing is sent, the refusal stays as it was.
    await userEvent.clear(box);
    await userEvent.type(box, `\n${OWN}`);
    await userEvent.click(c.getByRole('button', { name: 'Add' }));
    expect(requestsTo(fetchMock, 'PUT /api/v1/agents/a-web/recipients')).toHaveLength(1);
    expect(c.getByText('Line 1: not an age recipient')).toBeInTheDocument();
  });

  it('names the line in the German interface', async () => {
    mockApi(routes('admin', detail.encryption, { 'PUT /api/v1/agents/a-web/recipients': () => problem(422, 'recipients[1]: not an age recipient') }));
    renderApp('/agents/a-web', { lang: 'de' });
    const c = within(await screen.findByRole('region', { name: 'Verschlüsselungsschlüssel' }));
    await userEvent.type(c.getByRole('textbox', { name: 'Schlüssel hinzufügen' }), 'nonsense');
    await userEvent.click(c.getByRole('button', { name: 'Hinzufügen' }));
    expect(await c.findByText('Zeile 1: not an age recipient')).toBeInTheDocument();
  });

  it('shows the problem text as a warning', async () => {
    const text = 'encryption keys from the config file match more than one host named web-1; rename the hosts';
    mockApi(routes('viewer', { ...detail.encryption, problem: text }));
    renderApp('/agents/a-web');
    const c = await card();
    expect(c.getByText(text)).toBeInTheDocument();
  });
});
