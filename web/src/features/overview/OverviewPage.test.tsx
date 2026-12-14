import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { json, mockApi, problem, signedIn } from '../../test/api.ts';
import { agent, job } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';

const web = agent({ id: 'a-web', name: 'web-1' });
const db = agent({ id: 'a-db', name: 'db-1', online: false });

const jobs = [
  job({ agent_id: 'a-web', agent_name: 'web-1', name: 'files', health: 'ok' }),
  job({ agent_id: 'a-db', agent_name: 'db-1', name: 'pg', health: 'unknown', last_run: null, last_success_at: null, next_run_at: null, effective_policy: null }),
  job({ agent_id: 'a-web', agent_name: 'web-1', name: 'zeta', health: 'failed' }),
  job({ agent_id: 'a-db', agent_name: 'db-1', name: 'redis', health: 'warning' }),
  job({ agent_id: 'a-web', agent_name: 'web-1', name: 'alpha', health: 'failed' }),
  job({ agent_id: 'a-db', agent_name: 'db-1', name: 'mysql', health: 'failed' }),
];

function routes(overrides = {}) {
  return {
    ...signedIn('viewer'),
    'GET /api/v1/agents': () => json({ agents: [web, db] }),
    'GET /api/v1/jobs': () => json({ jobs }),
    'GET /api/v1/targets': () =>
      json({ targets: [{ id: 't1', name: 'offsite', type: 's3', latest_size_bytes: 3 * 1024 * 1024, managed: true, config_removed: false, used_by: [], s3: {} }] }),
    ...overrides,
  };
}

async function rows() {
  const table = await screen.findByRole('table', { name: 'Jobs' });
  return within(table).getAllByRole('row').slice(1);
}

describe('OverviewPage', () => {
  it('sorts failed first, then warning, unknown and ok; by host then job within a group', async () => {
    mockApi(routes());
    renderApp('/');
    const list = await rows();
    const order = list.map((r) => {
      const cells = within(r).getAllByRole('cell');
      return `${within(cells[1]).getByRole('link').textContent}/${within(cells[2]).getByRole('link').textContent}`;
    });
    expect(order).toEqual(['db-1/mysql', 'web-1/alpha', 'web-1/zeta', 'db-1/redis', 'db-1/pg', 'web-1/files']);
  });

  it('shows health with the status tokens and the summary tiles', async () => {
    mockApi(routes());
    renderApp('/');
    const list = await rows();
    expect(list.map((r) => r.querySelector('[data-slot="badge"]')?.getAttribute('data-tone'))).toEqual([
      'danger',
      'danger',
      'danger',
      'warning',
      'neutral',
      'success',
    ]);
    expect(screen.getByText('1 / 2')).toBeInTheDocument();
    expect(screen.getByText('Size of latest backups')).toBeInTheDocument();
    expect(screen.getByText('offsite')).toBeInTheDocument();
    expect(screen.getByText('3.0 MiB')).toBeInTheDocument();
  });

  it('shows overview counters as stat tiles with status tones', async () => {
    mockApi(routes());
    renderApp('/');
    await rows();
    const tile = (label: string) => {
      const el = screen.getByText(label).closest('[data-slot="stat-tile"]') as HTMLElement;
      return {
        value: el.querySelector('[data-slot="stat-tile-value"]')?.textContent,
        tone: el.querySelector('[data-slot="stat-tile-state"] [data-slot="badge"]')?.getAttribute('data-tone') ?? null,
        inked: el.querySelector('[data-slot="stat-tile-value"]')?.className.includes('text-destructive-on-wash'),
      };
    };
    expect(tile('Hosts online')).toMatchObject({ value: '1 / 2', tone: 'warning' });
    expect(tile('Failed jobs')).toEqual({ value: '3', tone: 'danger', inked: true });
    expect(tile('Jobs with warnings')).toMatchObject({ value: '1', tone: 'warning' });
    expect(tile('Jobs with unknown health')).toMatchObject({ value: '1', tone: 'neutral' });
    expect(tile('Healthy jobs')).toMatchObject({ value: '1', tone: 'success' });
  });

  it('draws a zero counter without a status tone', async () => {
    mockApi(routes({ 'GET /api/v1/jobs': () => json({ jobs: [jobs[0]] }), 'GET /api/v1/agents': () => json({ agents: [web] }) }));
    renderApp('/');
    await rows();
    const failed = screen.getByText('Failed jobs').closest('[data-slot="stat-tile"]') as HTMLElement;
    expect(failed.querySelector('[data-slot="stat-tile-value"]')).toHaveTextContent('0');
    expect(failed.querySelector('[data-slot="stat-tile-state"]')).toBeNull();
    const hosts = screen.getByText('Hosts online').closest('[data-slot="stat-tile"]') as HTMLElement;
    expect(hosts.querySelector('[data-slot="stat-tile-state"]')).toBeNull();
    expect(screen.getByText('All hosts are online.')).toBeInTheDocument();
  });

  it('marks the rows of an offline host and links to the host and job pages', async () => {
    mockApi(routes());
    renderApp('/');
    const list = await rows();
    const dbRow = list.find((r) => within(r).queryByText('mysql'))!;
    expect(within(dbRow).getByText('offline')).toBeInTheDocument();
    const webRow = list.find((r) => within(r).queryByText('alpha'))!;
    expect(within(webRow).queryByText('offline')).not.toBeInTheDocument();
    expect(within(dbRow).getByRole('link', { name: 'db-1' })).toHaveAttribute('href', '/agents/a-db');
    expect(within(dbRow).getByRole('link', { name: 'mysql' })).toHaveAttribute('href', '/jobs/a-db/mysql');
  });

  it('points to the Agents page when there are no hosts', async () => {
    mockApi(routes({ 'GET /api/v1/agents': () => json({ agents: null }), 'GET /api/v1/jobs': () => json({ jobs: null }), 'GET /api/v1/targets': () => json({ targets: null }) }));
    renderApp('/');
    const link = await screen.findByRole('link', { name: 'Add your first host' });
    expect(link).toHaveAttribute('href', '/agents');
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
  });

  it('keeps the old rows and shows a banner when a refetch fails', async () => {
    let failing = false;
    mockApi(routes({ 'GET /api/v1/jobs': () => (failing ? problem(500, 'hub is on fire') : json({ jobs })) }));
    const { queryClient } = renderApp('/');
    expect(await rows()).toHaveLength(6);
    failing = true;
    await queryClient.invalidateQueries({ queryKey: ['jobs'] });
    expect(await screen.findByRole('alert')).toHaveTextContent('hub is on fire');
    expect(await rows()).toHaveLength(6);
    await waitFor(() => expect(screen.getByText('mysql')).toBeInTheDocument());
  });

  it('shows the targets tile as unavailable, not empty, when /targets failed with no data', async () => {
    mockApi(routes({ 'GET /api/v1/targets': () => problem(500, 'targets broke') }));
    renderApp('/');
    await rows();
    expect(await screen.findByText('Targets are unavailable.')).toBeInTheDocument();
    expect(screen.queryByText('No targets configured.')).not.toBeInTheDocument();
  });

  it('shows the call to action when every host is revoked, and no jobs table', async () => {
    mockApi(routes({ 'GET /api/v1/agents': () => json({ agents: [agent({ id: 'a-web', revoked: true, online: false })] }) }));
    renderApp('/');
    expect(await screen.findByRole('link', { name: 'Add your first host' })).toBeInTheDocument();
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
  });

  it('labels the jobs of a revoked host "revoked", not "offline"', async () => {
    const revoked = agent({ id: 'a-db', name: 'db-1', online: false, revoked: true });
    mockApi(routes({ 'GET /api/v1/agents': () => json({ agents: [web, revoked] }) }));
    renderApp('/');
    const list = await rows();
    const dbRow = list.find((r) => within(r).queryByText('mysql'))!;
    expect(within(dbRow).getByText('revoked')).toBeInTheDocument();
    expect(within(dbRow).queryByText('offline')).not.toBeInTheDocument();
  });

  it('sorts a job whose last run was missed with the failed ones and shows the run as missed', async () => {
    const missed = job({
      agent_id: 'a-web',
      agent_name: 'web-1',
      name: 'beta',
      health: 'failed',
      last_run: { ...job().last_run!, status: 'missed', result: null, archive_name: '', size_bytes: 0 },
    });
    mockApi(routes({ 'GET /api/v1/jobs': () => json({ jobs: [...jobs, missed] }) }));
    renderApp('/');
    const list = await rows();
    const order = list.map((r) => within(within(r).getAllByRole('cell')[2]).getByRole('link').textContent);
    expect(order).toEqual(['mysql', 'alpha', 'beta', 'zeta', 'redis', 'pg', 'files']);
    const row = list.find((r) => within(r).queryByText('beta'))!;
    expect(within(row).getByText('Missed').closest('[data-slot="badge"]')).toHaveAttribute('data-tone', 'danger');
  });

  it('lists the offline hosts in a tile, with when each was last seen', async () => {
    const old = agent({ id: 'a-old', name: 'old-1', online: false, revoked: true });
    const fresh = agent({ id: 'a-new', name: 'new-1', online: false, last_seen_at: null });
    mockApi(routes({ 'GET /api/v1/agents': () => json({ agents: [web, { ...db, last_seen_at: new Date(Date.now() - 600_000).toISOString() }, old, fresh] }) }));
    renderApp('/');
    const tile = await screen.findByRole('region', { name: 'Offline hosts' });
    expect(within(tile).getByRole('link', { name: 'db-1' })).toHaveAttribute('href', '/agents/a-db');
    expect(within(tile).getByText('10 min. ago')).toBeInTheDocument();
    expect(within(tile).getByRole('link', { name: 'new-1' })).toBeInTheDocument();
    expect(within(tile).getByText('never')).toBeInTheDocument();
    expect(within(tile).queryByText('old-1')).not.toBeInTheDocument();
  });

  it('says so in the offline tile when every host is online', async () => {
    mockApi(routes({ 'GET /api/v1/agents': () => json({ agents: [web, { ...db, online: true }] }) }));
    renderApp('/');
    const tile = await screen.findByRole('region', { name: 'Offline hosts' });
    expect(within(tile).getByText('All hosts are online.')).toBeInTheDocument();
  });
});
