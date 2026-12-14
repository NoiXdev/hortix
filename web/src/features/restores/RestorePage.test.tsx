import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import { json, mockApi, requestsTo, signedIn } from '../../test/api.ts';
import { agent, restoreView, RESTORE_ID } from '../../test/fixtures.ts';
import type { RestoreStage } from './restoreState.ts';
import { formatDateTime, formatTime } from '../../i18n/format.ts';
import { renderApp } from '../../test/render.tsx';

const AGENT = '11111111-1111-4111-8111-111111111111';
const at = (s: number) => `2026-12-10T10:01:0${s}Z`;
const steps: Array<{ stage: RestoreStage; detail: string; at: string }> = [
  { stage: 'download', detail: '', at: at(1) },
  { stage: 'verify', detail: '', at: at(2) },
  { stage: 'safety_backup', detail: '', at: at(3) },
  { stage: 'stop', detail: '', at: at(4) },
  { stage: 'restore_entry', detail: 'volumes/pgdata', at: at(5) },
  { stage: 'start', detail: '', at: at(6) },
];

function routes(role: 'admin' | 'viewer', view: () => unknown) {
  return {
    ...signedIn(role),
    [`GET /api/v1/restores/${RESTORE_ID}`]: () => json(view()),
    'GET /api/v1/agents': () => json({ agents: [agent()] }),
  };
}

// The words of each Timeline entry, in the order drawn.
// (the clock time leads each entry and is left out here).
const stepTexts = (list: HTMLElement) =>
  within(list)
    .getAllByRole('listitem')
    .map((li) => li.querySelector('[data-slot="timeline-action"]')?.textContent?.replace(/^\d{2}:\d{2}:\d{2}/, ''));
// The tone of each entry's marker: its state.
const stepTones = (list: HTMLElement) =>
  within(list)
    .getAllByRole('listitem')
    .map((li) => li.querySelector('[data-slot="timeline-entry"]')?.getAttribute('data-tone'));

afterEach(() => vi.useRealTimers());

describe('RestorePage', () => {
  it.each([
    ['en', ['Downloading the archive', 'Verifying the archive', 'Safety backup', 'Stopping containers', 'Restoring volumes/pgdata', 'Starting containers'], 'Finished'],
    ['de', ['Archiv wird heruntergeladen', 'Archiv wird geprüft', 'Sicherheitsbackup', 'Container werden gestoppt', 'volumes/pgdata wird wiederhergestellt', 'Container werden gestartet'], 'Abgeschlossen'],
  ] as const)('shows the steps in order and the state (%s)', async (lang, names, badge) => {
    mockApi(routes('viewer', () => restoreView({ state: 'finished', finished_at: at(9), steps })));
    renderApp(`/restores/${RESTORE_ID}`, { lang });
    const list = await screen.findByRole('list', { name: lang === 'en' ? 'Steps' : 'Schritte' });
    expect(stepTexts(list)).toEqual(names);
    expect(screen.getAllByText(badge).length).toBeGreaterThan(0);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it.each([
    ['running', ['success', 'success', 'success', 'warning']],
    ['finished', ['success', 'success', 'success', 'success']],
    ['failed', ['success', 'success', 'success', 'danger']],
    ['interrupted', ['success', 'success', 'success', 'danger']],
  ] as const)('lists restore steps in order on the restore page with their states (%s)', async (state, tones) => {
    mockApi(routes('viewer', () => restoreView({ state, steps: steps.slice(0, 4) })));
    renderApp(`/restores/${RESTORE_ID}`);
    const list = await screen.findByRole('list', { name: 'Steps' });
    expect(list.closest('[data-slot="timeline"]')).not.toBeNull();
    expect(stepTexts(list)).toEqual(['Downloading the archive', 'Verifying the archive', 'Safety backup', 'Stopping containers']);
    expect(stepTones(list)).toEqual(tones);
  });

  it('shows the archive key in full, in mono', async () => {
    mockApi(routes('viewer', () => restoreView({ archive_key: 'db/2026-12-09T03-00-00.tar.zst.age' })));
    renderApp(`/restores/${RESTORE_ID}`);
    const key = await screen.findByText('db/2026-12-09T03-00-00.tar.zst.age');
    expect(key).toHaveClass('font-mono', 'break-all');
    expect(screen.getByRole('button', { name: /Copy archive/i })).toBeInTheDocument();
  });

  it('shows each step with its clock time', async () => {
    mockApi(routes('viewer', () => restoreView({ state: 'finished', finished_at: at(9), steps })));
    renderApp(`/restores/${RESTORE_ID}`);
    const list = await screen.findByRole('list', { name: 'Steps' });
    const times = within(list)
      .getAllByRole('listitem')
      .map((li) => li.querySelector('[data-slot="timeline-action"] time'));
    expect(times.map((el) => el?.textContent)).toEqual(steps.map((s) => formatTime(s.at)));
    expect(times.map((el) => el?.getAttribute('datetime'))).toEqual(steps.map((s) => s.at));
    expect(times[0]).toHaveAttribute('title', formatDateTime(steps[0].at));
    expect(times[0]).toHaveClass('font-mono');
  });

  it('shows the steps that arrived, even when intermediate ones are missing', async () => {
    mockApi(routes('viewer', () => restoreView({ state: 'failed', error: 'disk full', steps: [steps[0], steps[4]] })));
    renderApp(`/restores/${RESTORE_ID}`);
    const list = await screen.findByRole('list', { name: 'Steps' });
    expect(stepTexts(list)).toEqual([
      'Downloading the archive',
      'Restoring volumes/pgdata',
    ]);
    expect(screen.getByText('disk full')).toBeInTheDocument();
  });

  it('polls every 2 s while running and stops once finished', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setInterval', 'clearInterval'] });
    let state: 'running' | 'finished' = 'running';
    const fetchMock = mockApi(routes('viewer', () => restoreView({ state })));
    renderApp(`/restores/${RESTORE_ID}`);
    await screen.findByText('Running');
    const count = () => requestsTo(fetchMock, `GET /api/v1/restores/${RESTORE_ID}`).length;
    const before = count();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2100);
    });
    await waitFor(() => expect(count()).toBe(before + 1));

    state = 'finished';
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2100);
    });
    await screen.findByText('Finished');
    const after = count();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000);
    });
    expect(count()).toBe(after);
  });

  it.each([
    ['failed', true],
    ['interrupted', false],
  ] as const)('warns that containers may be stopped on a %s restore', async (state, leftStopped) => {
    mockApi(routes('viewer', () => restoreView({ state, left_stopped: leftStopped, error: 'boom' })));
    renderApp(`/restores/${RESTORE_ID}`);
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Containers may be stopped');
    expect(alert).toHaveTextContent('check the host');
  });

  it('does not warn about stopped containers when a failed restore left none', async () => {
    mockApi(routes('viewer', () => restoreView({ state: 'plan_failed', error: 'the host did not answer' })));
    renderApp(`/restores/${RESTORE_ID}`);
    await screen.findByText('the host did not answer');
    expect(screen.queryByText(/Containers may be stopped/)).not.toBeInTheDocument();
  });

  it('names the safety backup and links to restore it for admins only', async () => {
    const view = () => restoreView({ state: 'failed', left_stopped: true, safety_archive_key: 'db/pre.tar.zst.age' });
    mockApi(routes('admin', view));
    const { unmount } = renderApp(`/restores/${RESTORE_ID}`);
    const link = await screen.findByRole('link', { name: 'Restore this backup' });
    expect(link).toHaveAttribute('href', `/jobs/${AGENT}/db/restore?archive=db%2Fpre.tar.zst.age&kind=pre-restore`);
    expect(screen.getAllByText('db/pre.tar.zst.age').length).toBeGreaterThan(0);
    expect(screen.getByText(/restore from it to go back to the previous state/)).toBeInTheDocument();
    unmount();

    mockApi(routes('viewer', view));
    renderApp(`/restores/${RESTORE_ID}`);
    await screen.findByText('db/pre.tar.zst.age');
    expect(screen.queryByRole('link', { name: 'Restore this backup' })).not.toBeInTheDocument();
  });
});
