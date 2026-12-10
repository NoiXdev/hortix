import { describe, expect, it } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { mockApi, requestsTo } from '../../test/api.ts';
import { agent, archive, job } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';
import { ENTRIES, OTHER, SOURCE, wizardPath, wizardRoutes } from '../../test/restoreWizard.ts';

async function toSelection(user: UserEvent) {
  await user.click(await screen.findByRole('button', { name: 'Next' }));
  return screen.findByRole('group', { name: 'What to restore' });
}

async function planBody(fetchMock: ReturnType<typeof mockApi>, user: UserEvent) {
  await user.click(screen.getByRole('button', { name: 'Next' }));
  await user.click(await screen.findByRole('button', { name: 'Plan the restore' }));
  await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/restores')).toHaveLength(1));
  return (await requestsTo(fetchMock, 'POST /api/v1/restores')[0].clone().json()).selection;
}

describe('the selection step', () => {
  it.each<[string, (user: UserEvent) => Promise<void>, object]>([
    ['everything', async () => {}, { all: true, include_globals: false }],
    ['everything with the roles', async (user) => user.click(screen.getByRole('checkbox', { name: 'Include database roles' })), { all: true, include_globals: true }],
    [
      'chosen entries',
      async (user) => {
        await user.click(screen.getByRole('radio', { name: 'Choose entries' }));
        await user.click(screen.getByRole('checkbox', { name: /volumes\/pg\/data/ }));
        await user.click(screen.getByRole('checkbox', { name: /paths\/web\/srv__www/ }));
      },
      { paths: ['volumes/pg/data', 'paths/web/srv__www'], include_globals: false },
    ],
    [
      'chosen entries with the roles',
      async (user) => {
        await user.click(screen.getByRole('radio', { name: 'Choose entries' }));
        await user.click(screen.getByRole('checkbox', { name: /db\/pg\/app\.sql/ }));
        await user.click(screen.getByRole('checkbox', { name: 'Include database roles' }));
      },
      { paths: ['db/pg/app.sql', 'db/pg/_globals.sql'], include_globals: true },
    ],
  ])('plans %s', async (_, choose, want) => {
    const user = userEvent.setup();
    const fetchMock = mockApi(wizardRoutes());
    renderApp(wizardPath());
    await toSelection(user);
    await choose(user);
    expect(await planBody(fetchMock, user)).toEqual(want);
  });

  it('groups the entries by service with kind and size, without the roles', async () => {
    const user = userEvent.setup();
    mockApi(wizardRoutes());
    renderApp(wizardPath());
    await toSelection(user);
    await user.click(screen.getByRole('radio', { name: 'Choose entries' }));
    const pg = screen.getByRole('group', { name: 'pg' });
    expect(within(pg).getAllByRole('checkbox').map((c) => c.getAttribute('value'))).toEqual(['db/pg/app.sql', 'volumes/pg/data']);
    expect(within(pg).getByText('Database')).toBeInTheDocument();
    expect(within(pg).getByText('4.0 KiB')).toBeInTheDocument();
    expect(within(screen.getByRole('group', { name: 'web' })).getAllByRole('checkbox')).toHaveLength(1);
    expect(screen.queryByRole('checkbox', { name: /_globals/ })).not.toBeInTheDocument();
  });

  it('needs at least one chosen entry', async () => {
    const user = userEvent.setup();
    mockApi(wizardRoutes());
    renderApp(wizardPath());
    await toSelection(user);
    await user.click(screen.getByRole('radio', { name: 'Choose entries' }));
    expect(screen.getByRole('button', { name: 'Next' })).toBeDisabled();
    expect(screen.getByText('Please choose at least one entry.')).toBeInTheDocument();
  });

  it('offers the roles only when the archive has them', async () => {
    const user = userEvent.setup();
    mockApi(wizardRoutes({ entries: ENTRIES.filter((e) => e.kind !== 'db-globals') }));
    renderApp(wizardPath());
    await toSelection(user);
    expect(screen.queryByRole('checkbox', { name: 'Include database roles' })).not.toBeInTheDocument();
  });

  it('offers only everything without the contents', async () => {
    const user = userEvent.setup();
    mockApi(wizardRoutes({ archives: [archive({ has_manifest: false, run_id: null })] }));
    renderApp(wizardPath());
    const group = await toSelection(user);
    expect(within(group).getByRole('radio', { name: 'Everything' })).toBeChecked();
    expect(screen.queryByRole('radio', { name: 'Choose entries' })).not.toBeInTheDocument();
    expect(screen.queryByRole('checkbox', { name: 'Include database roles' })).not.toBeInTheDocument();
    expect(screen.getByText("Without the archive's contents only everything can be restored.")).toBeInTheDocument();
  });
});

describe('the target host step', () => {
  const ids = { offline: '77777777-7777-4777-8777-777777777777', revoked: '88888888-8888-4888-8888-888888888888', otherJob: '99999999-9999-4999-8999-999999999999' };
  const hosts = (sourceRevoked: boolean) => ({
    agents: [
      agent({ revoked: sourceRevoked }),
      agent({ id: OTHER, name: 'app-2' }),
      agent({ id: ids.offline, name: 'app-3', online: false }),
      agent({ id: ids.revoked, name: 'app-4', revoked: true }),
      agent({ id: ids.otherJob, name: 'app-5' }),
    ],
    jobs: [
      job(),
      job({ agent_id: OTHER, agent_name: 'app-2' }),
      job({ agent_id: ids.offline, agent_name: 'app-3' }),
      job({ agent_id: ids.revoked, agent_name: 'app-4' }),
      job({ agent_id: ids.otherJob, agent_name: 'app-5', name: 'web' }),
    ],
  });

  async function toTargets(user: UserEvent) {
    await toSelection(user);
    await user.click(screen.getByRole('button', { name: 'Next' }));
    return screen.findByRole('radiogroup', { name: 'Target host' });
  }

  it('lists the hosts with the job, the source first and checked, offline and revoked ones disabled with the reason', async () => {
    const user = userEvent.setup();
    const fetchMock = mockApi(wizardRoutes(hosts(false)));
    renderApp(wizardPath());
    const group = await toTargets(user);
    const radios = within(group).getAllByRole('radio');
    expect(radios.map((r) => [r.closest('label')?.textContent, (r as HTMLInputElement).checked, (r as HTMLInputElement).disabled])).toEqual([
      ['web-1Source host', true, false],
      ['app-2', false, false],
      ['app-3Offline', false, true],
      ['app-4Revoked', false, true],
    ]);

    await user.click(within(group).getByRole('radio', { name: 'app-2' }));
    await user.click(screen.getByRole('button', { name: 'Plan the restore' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/restores')).toHaveLength(1));
    const body = await requestsTo(fetchMock, 'POST /api/v1/restores')[0].clone().json();
    expect(body).toMatchObject({ source_agent: SOURCE, target_agent: OTHER });
  });

  it('never offers the host of a revoked source and checks nothing for it', async () => {
    const user = userEvent.setup();
    mockApi(wizardRoutes(hosts(true)));
    renderApp(wizardPath());
    const group = await toTargets(user);
    const source = within(group).getByRole('radio', { name: /web-1/ });
    expect(source).toBeDisabled();
    expect(source).not.toBeChecked();
    expect(within(group).getAllByRole('radio').filter((r) => (r as HTMLInputElement).checked)).toHaveLength(0);
    expect(screen.getByRole('button', { name: 'Plan the restore' })).toBeDisabled();
  });

  it('keeps an explicit choice that goes offline, disabled with the reason, and blocks planning', async () => {
    const user = userEvent.setup();
    let otherOnline = true;
    const fetchMock = mockApi(
      wizardRoutes({
        agents: () => [agent(), agent({ id: OTHER, name: 'app-2', online: otherOnline })],
        jobs: [job(), job({ agent_id: OTHER, agent_name: 'app-2' })],
      }),
    );
    const { queryClient } = renderApp(wizardPath());
    const group = await toTargets(user);
    await user.click(within(group).getByRole('radio', { name: 'app-2' }));

    otherOnline = false;
    await act(() => queryClient.invalidateQueries({ queryKey: ['agents'] }));
    const chosen = await within(group).findByRole('radio', { name: /app-2/ });
    await waitFor(() => expect(chosen).toBeDisabled());
    expect(chosen).toBeChecked();
    expect(chosen.closest('label')).toHaveTextContent('Offline');
    expect(within(group).getByRole('radio', { name: /web-1/ })).not.toBeChecked();
    expect(screen.getByRole('button', { name: 'Plan the restore' })).toBeDisabled();
    expect(requestsTo(fetchMock, 'POST /api/v1/restores')).toHaveLength(0);
  });
});
