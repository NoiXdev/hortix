import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { json, mockApi, signedIn } from '../../test/api.ts';
import { archive, job } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';

const AGENT = '11111111-1111-4111-8111-111111111111';

function routes(role: 'admin' | 'viewer', archives: unknown) {
  return {
    ...signedIn(role),
    [`GET /api/v1/jobs/${AGENT}/db`]: () => json(job()),
    'GET /api/v1/policies': () => json({ policies: [] }),
    'GET /api/v1/targets': () => json({ targets: [] }),
    'GET /api/v1/runs': () => json({ runs: [], next_cursor: '' }),
    'GET /api/v1/restores': () => json({ restores: [] }),
    'GET /api/v1/agents': () => json({ agents: [] }),
    [`GET /api/v1/jobs/${AGENT}/db/archives`]: () => json(archives),
  };
}

const body = {
  hub_key_kept: true,
  archives: [archive(), archive({ key: 'db/pre.tar.zst.age', kind: 'pre-restore', name: 'pre.tar.zst.age', size_bytes: 512, target_id: 't2', target_name: 'local' })],
  target_errors: [{ target_id: 't3', target_name: 'cold', error: 'timeout' }],
};

describe('ArchivesCard', () => {
  it('lists archives with kind, target, size and a warning per unreadable target', async () => {
    mockApi(routes('viewer', body));
    renderApp(`/jobs/${AGENT}/db`);
    const table = await screen.findByRole('table', { name: 'Archives' });
    const rows = within(table).getAllByRole('row').slice(1);
    expect(rows).toHaveLength(2);
    expect(within(rows[0]).getByText('Backup')).toBeInTheDocument();
    expect(within(rows[0]).getByText('offsite')).toBeInTheDocument();
    expect(within(rows[0]).getByText('3.0 MiB')).toBeInTheDocument();
    expect(within(rows[1]).getByText('Pre-restore')).toBeInTheDocument();
    expect(within(rows[1]).getByText('512 B')).toBeInTheDocument();
    expect(screen.getByText('Could not list target cold: timeout')).toBeInTheDocument();
  });

  it('marks archives the hub has no record of as unverified', async () => {
    mockApi(routes('viewer', { ...body, archives: [archive(), archive({ key: 'db/x.tar.zst.age', name: 'x.tar.zst.age', verified: false })] }));
    renderApp(`/jobs/${AGENT}/db`);
    const rows = within(await screen.findByRole('table', { name: 'Archives' })).getAllByRole('row').slice(1);
    expect(within(rows[0]).queryByText('Unverified')).not.toBeInTheDocument();
    expect(within(rows[1]).getByText('Unverified')).toBeInTheDocument();
  });

  it('shows the Restore link to admins only', async () => {
    mockApi(routes('admin', body));
    const { unmount } = renderApp(`/jobs/${AGENT}/db`);
    const table = await screen.findByRole('table', { name: 'Archives' });
    const links = within(table).getAllByRole('link', { name: 'Restore' });
    expect(links[0]).toHaveAttribute('href', `/jobs/${AGENT}/db/restore?archive=db%2F2026-12-09T03-00-00.tar.zst.age&target=t1`);
    expect(links[1]).toHaveAttribute('href', `/jobs/${AGENT}/db/restore?archive=db%2Fpre.tar.zst.age&target=t2&kind=pre-restore`);
    unmount();

    mockApi(routes('viewer', body));
    renderApp(`/jobs/${AGENT}/db`);
    await screen.findByRole('table', { name: 'Archives' });
    expect(screen.queryByRole('link', { name: 'Restore' })).not.toBeInTheDocument();
  });

  it('says so when there are no archives', async () => {
    mockApi(routes('viewer', { hub_key_kept: false, archives: null, target_errors: null }));
    renderApp(`/jobs/${AGENT}/db`);
    expect(await screen.findByText('No archives found.')).toBeInTheDocument();
  });
});
