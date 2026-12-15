import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { json, mockApi, problem, signedIn } from '../../test/api.ts';
import { job, run } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';

const AGENT = '11111111-1111-4111-8111-111111111111';
const RUN_ID = '33333333-3333-4333-8333-333333333333';
const PATH = `/jobs/${AGENT}/db/runs/${RUN_ID}`;

const partial = run({
  status: 'partial',
  trigger: 'manual',
  size_bytes: 5 * 1024 * 1024,
  result: {
    error: '',
    manifest: {},
    problems: [{ container: 'stray', label: 'hortix.keep', message: 'unknown label' }],
    steps: [
      { name: 'dump', ok: true, duration_ms: 1500, message: '' },
      { name: 'upload', ok: false, duration_ms: 90_000, message: 'one target failed' },
    ],
    targets: [
      { target_id: 't1', uploaded: true, deleted_count: 2, error: '' },
      { target_id: 't2', uploaded: false, deleted_count: 0, error: 'access denied' },
    ],
    warnings: ['volume was busy'],
  },
});

function routes(over = {}) {
  return {
    ...signedIn('viewer'),
    [`GET /api/v1/jobs/${AGENT}/db`]: () => json(job()),
    [`GET /api/v1/runs/${RUN_ID}`]: () => json(partial),
    'GET /api/v1/targets': () =>
      json({
        targets: [
          { id: 't1', name: 'offsite', type: 's3', latest_size_bytes: 0, managed: false, config_removed: false, used_by: [], s3: {} },
          { id: 't2', name: 'archive', type: 's3', latest_size_bytes: 0, managed: false, config_removed: false, used_by: [], s3: {} },
        ],
      }),
    ...over,
  };
}

describe('RunDetail', () => {
  it('shows a partial run with exactly one failed target', async () => {
    mockApi(routes());
    renderApp(PATH);
    expect(await screen.findByText('Partial')).toBeInTheDocument();
    expect(screen.getByText('db-2026-12-09.tar.zst.age')).toBeInTheDocument();
    expect(screen.getByText('5.0 MiB')).toBeInTheDocument();
    const targets = screen.getByRole('table', { name: 'Targets' });
    const rows = within(targets).getAllByRole('row').slice(1);
    expect(rows).toHaveLength(2);
    expect(within(rows[0]).getByText('offsite')).toBeInTheDocument();
    expect(within(rows[0]).getByText('Uploaded')).toBeInTheDocument();
    expect(within(rows[1]).getByText('archive')).toBeInTheDocument();
    expect(within(rows[1]).getByText('access denied')).toBeInTheDocument();
    expect(within(targets).getAllByText('Failed')).toHaveLength(1);
    expect(within(targets).getAllByText('Uploaded')).toHaveLength(1);
  });

  it('shows steps with durations, warnings and problems', async () => {
    mockApi(routes());
    renderApp(PATH);
    const steps = await screen.findByRole('table', { name: 'Steps' });
    expect(within(steps).getByText('1.5 s')).toBeInTheDocument();
    expect(within(steps).getByText('1 min 30 s')).toBeInTheDocument();
    expect(within(steps).getByText('one target failed')).toBeInTheDocument();
    expect(screen.getByText('volume was busy')).toBeInTheDocument();
    expect(screen.getByText('unknown label')).toBeInTheDocument();
  });

  it('shows the error of a failed run and copes with a null result', async () => {
    mockApi(
      routes({
        [`GET /api/v1/runs/${RUN_ID}`]: () => json(run({ status: 'failed', result: { error: 'docker daemon unreachable', problems: null, steps: null, targets: null, warnings: null } })),
      }),
    );
    const view = renderApp(PATH);
    expect(await screen.findByText('docker daemon unreachable')).toBeInTheDocument();
    view.unmount();
    mockApi(routes({ [`GET /api/v1/runs/${RUN_ID}`]: () => json(run({ status: 'running', finished_at: null, result: null })) }));
    renderApp(PATH);
    expect(await screen.findByText('Running')).toBeInTheDocument();
  });

  it('lists the recipients the archive was encrypted to, or says they were not recorded', async () => {
    const withKeys = run({ result: { ...partial.result!, manifest: { recipients: ['age1aaa', 'age1bbb'] } } });
    mockApi(routes({ [`GET /api/v1/runs/${RUN_ID}`]: () => json(withKeys) }));
    const view = renderApp(PATH);
    const list = await screen.findByRole('region', { name: 'Encrypted to' });
    expect(within(list).getByText('age1aaa')).toBeInTheDocument();
    expect(within(list).getByText('age1bbb')).toBeInTheDocument();
    view.unmount();
    mockApi(routes());
    renderApp(PATH);
    const none = await screen.findByRole('region', { name: 'Encrypted to' });
    expect(within(none).getByText('not recorded')).toBeInTheDocument();
  });

  it('has no recipients section for a run without an archive', async () => {
    mockApi(
      routes({
        [`GET /api/v1/runs/${RUN_ID}`]: () =>
          json(run({ status: 'failed', archive_name: '', size_bytes: 0, result: { error: 'docker daemon unreachable', problems: null, steps: null, targets: null, warnings: null } })),
      }),
    );
    renderApp(PATH);
    expect(await screen.findByText('docker daemon unreachable')).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Encrypted to' })).not.toBeInTheDocument();
  });

  it('shows the problem when the run is not found', async () => {
    mockApi(routes({ [`GET /api/v1/runs/${RUN_ID}`]: () => problem(404, 'run not found') }));
    renderApp(PATH);
    expect(await screen.findByRole('alert')).toHaveTextContent('run not found');
  });
});
