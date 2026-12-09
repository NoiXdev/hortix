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
  const table = await screen.findByRole('table');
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
    expect(list.map((r) => r.querySelector('[data-health]')?.getAttribute('data-health'))).toEqual([
      'failed',
      'failed',
      'failed',
      'warning',
      'unknown',
      'ok',
    ]);
    expect(screen.getByText('1 / 2')).toBeInTheDocument();
    expect(screen.getByText('Size of latest backups')).toBeInTheDocument();
    expect(screen.getByText('offsite')).toBeInTheDocument();
    expect(screen.getByText('3.0 MiB')).toBeInTheDocument();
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
});
