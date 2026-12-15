import { describe, expect, it } from 'vitest';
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
    await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/agents/a-web/recipients')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'PUT /api/v1/agents/a-web/recipients')[0].clone().json()).toEqual({ recipients: [] });
  });

  it('shows why a key is refused and keeps the input', async () => {
    mockApi(
      routes('admin', detail.encryption, {
        'PUT /api/v1/agents/a-web/recipients': () => problem(422, 'validation failed', { errors: [{ location: 'body.recipients[1]', message: 'not an age recipient' }] }),
      }),
    );
    renderApp('/agents/a-web');
    const c = await card();
    await userEvent.type(c.getByRole('textbox', { name: 'Add keys' }), 'nonsense');
    await userEvent.click(c.getByRole('button', { name: 'Add' }));
    expect(await c.findByText(/recipients\[1\]: not an age recipient/)).toBeInTheDocument();
    expect(c.getByRole('textbox', { name: 'Add keys' })).toHaveValue('nonsense');
  });

  it('shows the problem text as a warning', async () => {
    const text = 'encryption keys from the config file match more than one host named web-1; rename the hosts';
    mockApi(routes('viewer', { ...detail.encryption, problem: text }));
    renderApp('/agents/a-web');
    const c = await card();
    expect(c.getByText(text)).toBeInTheDocument();
  });
});
