import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, requestsTo, signedIn } from '../../test/api.ts';
import { job, run } from '../../test/fixtures.ts';
import { formatDateTime } from '../../i18n/format.ts';
import { renderApp } from '../../test/render.tsx';

const AGENT = '11111111-1111-4111-8111-111111111111';
const SAME = '2026-12-09T03:00:00Z';
const id = (n: number) => `00000000-0000-4000-8000-00000000000${n}`;
const mk = (n: number, over = {}) => run({ id: id(n), started_at: SAME, finished_at: '2026-12-09T03:00:30Z', ...over });

function rows() {
  return within(screen.getByRole('table', { name: 'Runs' }))
    .getAllByRole('row')
    .slice(1);
}

describe('RunList', () => {
  it('loads more by cursor and appends without duplicates when timestamps are equal', async () => {
    const fetchMock = mockApi({
      ...signedIn('viewer'),
      [`GET /api/v1/jobs/${AGENT}/db`]: () => json(job()),
      'GET /api/v1/policies': () => json({ policies: [] }),
      'GET /api/v1/targets': () => json({ targets: [] }),
      'GET /api/v1/runs': (req) => {
        const cursor = new URL(req.url).searchParams.get('cursor');
        if (!cursor) return json({ runs: [mk(1), mk(2)], next_cursor: 'c1' });
        if (cursor === 'c1') return json({ runs: [mk(2), mk(3, { status: 'failed' })], next_cursor: '' });
        return json({ runs: [], next_cursor: '' });
      },
    });
    renderApp(`/jobs/${AGENT}/db`);
    await screen.findByRole('table', { name: 'Runs' });
    await waitFor(() => expect(rows()).toHaveLength(2));
    const first = new URL(requestsTo(fetchMock, 'GET /api/v1/runs')[0].url).searchParams;
    expect(first.get('agent')).toBe(AGENT);
    expect(first.get('job')).toBe('db');
    expect(first.get('limit')).toBe('50');
    expect(rows()).toHaveLength(2);

    await userEvent.click(screen.getByRole('button', { name: 'Load more' }));
    await screen.findByText('Failed');
    expect(rows()).toHaveLength(3);
    expect(new URL(requestsTo(fetchMock, 'GET /api/v1/runs')[1].url).searchParams.get('cursor')).toBe('c1');
    expect(screen.queryByRole('button', { name: 'Load more' })).not.toBeInTheDocument();
  });

  it('shows runs with a null result and links each to its detail page', async () => {
    mockApi({
      ...signedIn('viewer'),
      [`GET /api/v1/jobs/${AGENT}/db`]: () => json(job()),
      'GET /api/v1/policies': () => json({ policies: [] }),
      'GET /api/v1/targets': () => json({ targets: [] }),
      'GET /api/v1/runs': () => json({ runs: [mk(1, { result: null, trigger: 'manual', size_bytes: 3 * 1024 * 1024 })], next_cursor: '' }),
    });
    renderApp(`/jobs/${AGENT}/db`);
    await screen.findByRole('table', { name: 'Runs' });
    await waitFor(() => expect(rows()).toHaveLength(1));
    const cells = within(rows()[0]);
    expect(cells.getByText('Manual')).toBeInTheDocument();
    expect(cells.getByText('30 s')).toBeInTheDocument();
    expect(cells.getByText('3.0 MiB')).toBeInTheDocument();
    expect(cells.getAllByRole('link')[0]).toHaveAttribute('href', `/jobs/${AGENT}/db/runs/${id(1)}`);
  });

  it.each([
    ['en', 'Missed: expected at'],
    ['de', 'Ausgeblieben: erwartet um'],
  ] as const)('shows a missed run (%s) with its expected time and no link to a result', async (lang, text) => {
    const expected = '2026-12-09T03:00:00Z';
    mockApi({
      ...signedIn('viewer'),
      [`GET /api/v1/jobs/${AGENT}/db`]: () => json(job()),
      'GET /api/v1/policies': () => json({ policies: [] }),
      'GET /api/v1/targets': () => json({ targets: [] }),
      'GET /api/v1/runs': () =>
        json({
          runs: [mk(1, { status: 'missed', result: null, archive_name: '', size_bytes: 0, started_at: expected, finished_at: expected }), mk(2)],
          next_cursor: '',
        }),
    });
    renderApp(`/jobs/${AGENT}/db`, { lang });
    await waitFor(() => expect(within(screen.getByRole('table', { name: lang === 'en' ? 'Runs' : 'Läufe' })).getAllByRole('row')).toHaveLength(3));
    const missed = within(screen.getByRole('table', { name: lang === 'en' ? 'Runs' : 'Läufe' })).getAllByRole('row')[1];
    const time = formatDateTime(expected).slice(0, 16).replace('T', ' ');
    const badge = within(missed).getByText(`${text} ${time}`).closest('[data-slot="badge"]');
    expect(badge).toHaveAttribute('data-tone', 'danger');
    expect(within(missed).queryByRole('link')).not.toBeInTheDocument();
    expect(within(missed).queryByText('0 ms')).not.toBeInTheDocument();
  });
});
