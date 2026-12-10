import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo } from '../../test/api.ts';
import { agent, job, RESTORE_ID, restoreView } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';
import { OTHER, PLAN, walkToConfirm, wizardPath, wizardRoutes } from '../../test/restoreWizard.ts';

const START = `POST /api/v1/restores/${RESTORE_ID}/start`;

afterEach(() => vi.useRealTimers());

describe('the confirm step', () => {
  it('polls every 2 s while the host plans, then shows the plan as the host wrote it', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setInterval', 'clearInterval'] });
    const user = userEvent.setup();
    let state: 'planning' | 'planned' = 'planning';
    const fetchMock = mockApi(wizardRoutes({ restore: () => restoreView({ state, plan: state === 'planned' ? PLAN : null, started_at: null }) }));
    renderApp(wizardPath());
    await walkToConfirm(user);
    expect(await screen.findByText('The host is planning the restore…')).toBeInTheDocument();
    expect(screen.queryByLabelText('Type the job name to confirm')).not.toBeInTheDocument();
    const count = () => requestsTo(fetchMock, `GET /api/v1/restores/${RESTORE_ID}`).length;
    const before = count();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2100);
    });
    await waitFor(() => expect(count()).toBe(before + 1));

    state = 'planned';
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2100);
    });
    // The host's lines verbatim, stops and skips included, and nothing
    // listed twice.
    const lines = await screen.findByRole('list', { name: 'The plan' });
    expect(within(lines).getAllByRole('listitem').map((li) => li.textContent)).toEqual(PLAN.lines);
    const steps = screen.getByRole('list', { name: 'Restore steps' });
    expect(within(screen.getByRole('main')).getAllByRole('list').filter((l) => l !== steps)).toEqual([lines]);
    expect(screen.getAllByText(/db-pg-1 during the restore/)).toHaveLength(1);
    expect(screen.getAllByText(/paths\/web\/srv__www/)).toHaveLength(1);
    const after = count();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(4100);
    });
    expect(count()).toBe(after);
  });

  it('shows the error of a failed plan and goes back to the target host', async () => {
    const user = userEvent.setup();
    mockApi(wizardRoutes({ restore: () => restoreView({ state: 'plan_failed', error: 'nothing to restore', started_at: null }) }));
    renderApp(wizardPath());
    await walkToConfirm(user);
    expect(await screen.findByText('nothing to restore')).toBeInTheDocument();
    expect(screen.getByText('Planning failed. Nothing was changed.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Start restore' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(await screen.findByRole('radiogroup', { name: 'Target host' })).toBeInTheDocument();
  });

  it.each(['DB', 'db ', ' db', 'd'])('does not start on the confirmation %j', async (typed) => {
    const user = userEvent.setup();
    const fetchMock = mockApi(wizardRoutes());
    renderApp(wizardPath());
    await walkToConfirm(user);
    const field = await screen.findByLabelText('Type the job name to confirm');
    expect(screen.getByText('Type db exactly as shown. Start restore is enabled once it matches.')).toBeInTheDocument();
    await user.type(field, typed);
    const start = screen.getByRole('button', { name: 'Start restore' });
    expect(start).toBeDisabled();
    await user.click(start);
    expect(requestsTo(fetchMock, START)).toHaveLength(0);
  });

  it.each([
    ['inline at the confirmation', problem(422, 'type the job name to confirm', { errors: [{ location: 'body.confirm', message: 'type the job name to confirm' }] }), 'field'],
    ['in a banner for another field', problem(422, 'the job is no longer on the host', { errors: [{ location: 'body.job', message: 'the job is no longer on the host' }] }), 'banner'],
    ['in a banner for a conflict', problem(409, 'a restore of this job is already active'), 'banner'],
    ['in a banner for an offline host', problem(409, 'agent offline'), 'banner'],
  ])('shows a refused start %s', async (_, response, where) => {
    const user = userEvent.setup();
    mockApi(wizardRoutes({ start: () => response.clone() }));
    const { history } = renderApp(wizardPath());
    await walkToConfirm(user);
    const field = await screen.findByLabelText('Type the job name to confirm');
    await user.type(field, 'db');
    await user.click(screen.getByRole('button', { name: 'Start restore' }));
    const detail = (await response.clone().json()).detail as string;
    const shown = await screen.findByText(detail);
    if (where === 'field') {
      expect(field).toHaveAttribute('aria-invalid', 'true');
    } else {
      expect(shown.closest('[role="alert"]')).not.toBeNull();
      expect(field).not.toHaveAttribute('aria-invalid');
    }
    expect(history.location.pathname).toContain('/restore');
    expect(history.location.pathname).not.toContain('/restores/');
  });

  it('shows a refused plan in a banner and plans again', async () => {
    const user = userEvent.setup();
    let refuse = true;
    const fetchMock = mockApi(wizardRoutes({ plan: () => (refuse ? problem(409, 'the job is running') : Response.json({ id: RESTORE_ID }, { status: 202 })) }));
    renderApp(wizardPath());
    await walkToConfirm(user);
    expect((await screen.findByText('the job is running')).closest('[role="alert"]')).not.toBeNull();
    refuse = false;
    await user.click(screen.getByRole('button', { name: 'Plan again' }));
    expect(await screen.findByText(PLAN.lines[0])).toBeInTheDocument();
    expect(requestsTo(fetchMock, 'POST /api/v1/restores')).toHaveLength(2);
  });

  it('names the planned host, even when it goes offline and the source is online', async () => {
    const user = userEvent.setup();
    let otherOnline = true;
    mockApi(
      wizardRoutes({
        agents: () => [agent(), agent({ id: OTHER, name: 'app-2', online: otherOnline })],
        jobs: [job(), job({ agent_id: OTHER, agent_name: 'app-2' })],
        restore: () => restoreView({ state: 'planned', plan: PLAN, target_agent_id: OTHER, started_at: null }),
      }),
    );
    const { queryClient } = renderApp(wizardPath());
    await user.click(await screen.findByRole('button', { name: 'Next' }));
    await user.click(await screen.findByRole('button', { name: 'Next' }));
    await user.click(await screen.findByRole('radio', { name: 'app-2' }));
    await user.click(screen.getByRole('button', { name: 'Plan the restore' }));
    expect(await screen.findByText(/listed above on app-2\./)).toBeInTheDocument();

    otherOnline = false;
    await act(() => queryClient.invalidateQueries({ queryKey: ['agents'] }));
    await waitFor(() => expect(queryClient.getQueryData<Array<{ online: boolean }>>(['agents'])?.[1].online).toBe(false));
    expect(screen.getByText(/listed above on app-2\./)).toBeInTheDocument();
    expect(screen.queryByText(/listed above on web-1/)).not.toBeInTheDocument();
  });

  it('shows the newest plan when an earlier plan request answers late', async () => {
    const user = userEvent.setup();
    const LATE = '44444444-4444-4444-8444-444444444444';
    let answerLate: (r: Response) => void = () => {};
    let calls = 0;
    const fetchMock = mockApi({
      ...wizardRoutes({ restore: () => restoreView({ state: 'planned', plan: { lines: ['the newest plan'], stop: [], unmapped: [] }, started_at: null }) }),
      'POST /api/v1/restores': () => (++calls === 1 ? new Promise<Response>((resolve) => (answerLate = resolve)) : json({ id: RESTORE_ID }, 202)),
      [`GET /api/v1/restores/${LATE}`]: () => json(restoreView({ id: LATE, state: 'planned', plan: { lines: ['the stale plan'], stop: [], unmapped: [] }, started_at: null })),
    });
    renderApp(wizardPath());
    await walkToConfirm(user);
    await screen.findByText('The host is planning the restore…');
    await user.click(screen.getByRole('button', { name: 'Back' }));
    await user.click(await screen.findByRole('button', { name: 'Plan the restore' }));
    expect(await screen.findByText('the newest plan')).toBeInTheDocument();

    await act(async () => {
      answerLate(json({ id: LATE }, 202));
      await new Promise((resolve) => setTimeout(resolve, 50));
    });
    expect(screen.getByText('the newest plan')).toBeInTheDocument();
    expect(screen.queryByText('the stale plan')).not.toBeInTheDocument();
    expect(requestsTo(fetchMock, `GET /api/v1/restores/${LATE}`)).toHaveLength(0);
  });
});
