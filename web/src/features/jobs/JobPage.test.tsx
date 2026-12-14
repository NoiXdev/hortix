import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn, type MockHandler } from '../../test/api.ts';
import { job, policy, run } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';
import { chooseOption } from '../../test/select.ts';

const AGENT = '11111111-1111-4111-8111-111111111111';
const PATH = `/jobs/${AGENT}/db`;
const JOB_ROUTE = `GET /api/v1/jobs/${AGENT}/db`;

const nightly = policy({ id: 'p1', name: 'nightly', default: true });
const weekly = policy({ id: 'p2', name: 'weekly', schedule: '0 4 * * 0', target_ids: ['t1', 't2'], retention: { keep_daily: 0, keep_last: 3, keep_monthly: 6, keep_weekly: 0 } });

function routes(role: 'admin' | 'viewer', overrides: Record<string, MockHandler> = {}) {
  return {
    ...signedIn(role),
    [JOB_ROUTE]: () =>
      json(
        job({
          members: [{ service: 'postgres', container: 'app-db-1', what: ['dump', 'volume'], credential: 'pg-main' }],
          problems: [{ container: 'stray', label: 'hortix.keep', message: 'unknown label' }],
        }),
      ),
    'GET /api/v1/policies': () => json({ policies: [nightly, weekly] }),
    'GET /api/v1/targets': () => json({ targets: [{ id: 't1', name: 'offsite', type: 's3', latest_size_bytes: 0, managed: false, config_removed: false, used_by: [], s3: {} }] }),
    'GET /api/v1/runs': () => json({ runs: [run()], next_cursor: '' }),
    ...overrides,
  };
}

describe('JobPage', () => {
  it('shows the default policy card, members and label problems', async () => {
    mockApi(routes('viewer'));
    renderApp(PATH);
    expect(await screen.findByRole('heading', { name: 'db' })).toBeInTheDocument();
    expect(await screen.findByRole('link', { name: 'web-1' })).toHaveAttribute('href', `/agents/${AGENT}`);
    expect(screen.getByText('0 3 * * *')).toBeInTheDocument();
    expect(await screen.findByText('offsite')).toBeInTheDocument();
    expect(screen.getByText('Default policy')).toBeInTheDocument();
    expect(screen.getByText('Daily 7, Weekly 4')).toBeInTheDocument();
    const members = screen.getByRole('table', { name: 'Members' });
    expect(within(members).getByText('app-db-1')).toBeInTheDocument();
    expect(within(members).getByText('dump, volume')).toBeInTheDocument();
    expect(within(members).getByText('pg-main')).toBeInTheDocument();
    expect(screen.getByText('unknown label')).toBeInTheDocument();
  });

  it('shows the policy facts as a description list and links back to the host from the page header', async () => {
    const user = userEvent.setup();
    mockApi(routes('viewer', { [`GET /api/v1/agents/${AGENT}`]: () => json({ id: AGENT, name: 'web-1', version: '1', online: true, revoked: false, last_seen_at: null, created_at: '2026-12-01T10:00:00Z', timezone: '', orphans: [] }), 'GET /api/v1/jobs': () => json({ jobs: [] }) }));
    const { history } = renderApp(PATH);
    const policy = await screen.findByRole('region', { name: 'Policy' });
    await within(policy).findByText('offsite');
    const facts = policy.querySelector('[data-slot="description-list"]') as HTMLElement;
    expect(within(facts).getAllByRole('term').map((dt) => dt.textContent)).toEqual(['Policy', 'Schedule', 'Next run', 'Targets', 'Retention']);
    expect(within(facts).getByText('0 3 * * *')).toHaveClass('font-mono');
    const back = screen.getByRole('link', { name: 'web-1' });
    expect(back).toHaveAttribute('data-slot', 'page-header-back');
    await user.click(back);
    await waitFor(() => expect(history.location.pathname).toBe(`/agents/${AGENT}`));
  });

  it('shows an assigned policy without the default marker', async () => {
    mockApi(
      routes('viewer', {
        [JOB_ROUTE]: () => json(job({ policy_id: 'p2', effective_policy: { id: 'p2', name: 'weekly', schedule: '0 4 * * 0', is_default: false } })),
      }),
    );
    renderApp(PATH);
    expect(await screen.findByText('0 4 * * 0')).toBeInTheDocument();
    expect(screen.getByText('weekly')).toBeInTheDocument();
    expect(screen.queryByText('Default policy')).not.toBeInTheDocument();
    expect(await screen.findByText('Last 3, Monthly 6')).toBeInTheDocument();
  });

  it('lets an admin assign a policy and return to the default', async () => {
    let assigned: string | null = null;
    const fetchMock = mockApi(
      routes('admin', {
        [JOB_ROUTE]: () =>
          json(
            assigned
              ? job({ policy_id: assigned, effective_policy: { id: assigned, name: 'weekly', schedule: '0 4 * * 0', is_default: false } })
              : job(),
          ),
        [`PUT /api/v1/jobs/${AGENT}/db/policy`]: async (req) => {
          assigned = ((await req.clone().json()) as { policy_id: string | null }).policy_id;
          return new Response(null, { status: 204 });
        },
      }),
    );
    renderApp(PATH);
    const select = await screen.findByRole('combobox', { name: 'Policy' });
    await waitFor(() => expect(select).toBeEnabled());
    expect(select).toHaveTextContent('Default policy (nightly)');
    await userEvent.click(select);
    expect(await screen.findByRole('option', { name: 'Default policy (nightly)' })).toBeInTheDocument();
    await userEvent.click(screen.getByRole('option', { name: 'weekly' }));
    await waitFor(() => expect(screen.getByText('0 4 * * 0')).toBeInTheDocument());
    expect(await requestsTo(fetchMock, `PUT /api/v1/jobs/${AGENT}/db/policy`)[0].clone().json()).toEqual({ policy_id: 'p2' });
    await chooseOption('Policy', 'Default policy (nightly)');
    await waitFor(() => expect(screen.getByText('0 3 * * *')).toBeInTheDocument());
    expect(await requestsTo(fetchMock, `PUT /api/v1/jobs/${AGENT}/db/policy`)[1].clone().json()).toEqual({ policy_id: null });
  });

  it('shows why the policy select is disabled when the policies fail to load', async () => {
    mockApi(routes('admin', { 'GET /api/v1/policies': () => problem(500, 'policy store unavailable') }));
    renderApp(PATH);
    const select = await screen.findByRole('combobox', { name: 'Policy' });
    expect(select).toBeDisabled();
    const card = select.closest('[data-slot="section"]') as HTMLElement;
    expect(await within(card).findByRole('alert')).toHaveTextContent('policy store unavailable');
  });

  it('shows no select and no run button to a viewer', async () => {
    mockApi(routes('viewer'));
    renderApp(PATH);
    await screen.findByRole('heading', { name: 'db' });
    expect(screen.queryByRole('combobox', { name: 'Policy' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Run now' })).not.toBeInTheDocument();
  });

  const RUN = `POST /api/v1/jobs/${AGENT}/db/run`;
  it.each([
    ['202', () => json({ request_id: 'r1' }, 202), 'Backup requested'],
    ['agent offline', () => problem(409, 'agent offline'), 'Agent is offline'],
    ['no policy', () => problem(409, 'no policy applies to the job'), 'No policy applies to this job'],
    ['delivery unknown', () => problem(504, 'agent did not accept the request in time'), 'Request sent; delivery unknown'],
    ['other failure', () => problem(500, 'hub is on fire'), 'hub is on fire'],
  ])('run now: %s', async (_name, answer, message) => {
    const fetchMock = mockApi(routes('admin', { [RUN]: answer }));
    renderApp(PATH);
    await userEvent.click(await screen.findByRole('button', { name: 'Run now' }));
    expect(await screen.findByText(message)).toBeInTheDocument();
    expect(requestsTo(fetchMock, RUN)).toHaveLength(1);
  });

  it('refetches the run list after a successful run now', async () => {
    const fetchMock = mockApi(routes('admin', { [RUN]: () => json({ request_id: 'r1' }, 202) }));
    renderApp(PATH);
    await userEvent.click(await screen.findByRole('button', { name: 'Run now' }));
    await screen.findByText('Backup requested');
    await waitFor(() => expect(requestsTo(fetchMock, 'GET /api/v1/runs').length).toBeGreaterThan(1));
  });

  it('shows the run button as loading while the request is pending', async () => {
    let release: (r: Response) => void = () => {};
    const fetchMock = mockApi(routes('admin', { [RUN]: () => new Promise<Response>((resolve) => (release = resolve)) }));
    renderApp(PATH);
    const button = await screen.findByRole('button', { name: 'Run now' });
    await userEvent.click(button);
    await waitFor(() => expect(button).toHaveAttribute('aria-busy', 'true'));
    expect(button).toHaveAttribute('aria-disabled', 'true');
    await userEvent.click(button);
    expect(requestsTo(fetchMock, RUN)).toHaveLength(1);
    release(json({ request_id: 'r1' }, 202));
    await waitFor(() => expect(button).not.toHaveAttribute('aria-busy'));
  });

  it('keeps the job on screen with a banner when a refetch fails', async () => {
    let failing = false;
    mockApi(routes('viewer', { [JOB_ROUTE]: () => (failing ? problem(500, 'hub is on fire') : json(job())) }));
    const { queryClient } = renderApp(PATH);
    await screen.findByRole('heading', { name: 'db' });
    failing = true;
    await queryClient.invalidateQueries({ queryKey: ['jobs'] });
    expect(await screen.findByRole('alert')).toHaveTextContent('hub is on fire');
    expect(screen.getByRole('heading', { name: 'db' })).toBeInTheDocument();
  });
});
