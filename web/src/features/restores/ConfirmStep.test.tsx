import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { mockApi, problem, requestsTo } from '../../test/api.ts';
import { RESTORE_ID, restoreView } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';
import { PLAN, walkToConfirm, wizardPath, wizardRoutes } from './wizardTestkit.ts';

const START = `POST /api/v1/restores/${RESTORE_ID}/start`;

afterEach(() => vi.useRealTimers());

describe('the confirm step', () => {
  it('polls every 2 s while the host plans, then shows the plan, the stop list and what is skipped', async () => {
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
    const lines = await screen.findByRole('list', { name: 'Will be restored' });
    expect(lines).toHaveTextContent(PLAN.lines[0]);
    expect(lines).toHaveTextContent(PLAN.lines[1]);
    expect(screen.getByRole('list', { name: 'Containers stopped during the restore' })).toHaveTextContent('db-pg-1');
    expect(screen.getByRole('list', { name: 'Will be skipped (no matching container on the target host)' })).toHaveTextContent('paths/web/srv__www');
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
});
