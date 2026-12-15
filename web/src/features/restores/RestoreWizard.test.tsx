import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { mockApi, problem, requestsTo } from '../../test/api.ts';
import { archive, RESTORE_ID } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';
import { chooseOption } from '../../test/select.ts';
import { secretPlaces } from '../../test/secrets.ts';
import { ARCHIVE, KEY, PLAN, SOURCE, walkToConfirm, wizardPath, wizardRoutes } from '../../test/restoreWizard.ts';

// Each step as its label reads (Brix's Stepper starts it with the state as
// hidden text) and its aria-current.
const stepNames = () =>
  within(screen.getByRole('list', { name: 'Restore steps' }))
    .getAllByRole('listitem')
    .map((li) => [li.querySelector('[data-slot="stepper-label"]')?.textContent, li.getAttribute('aria-current')]);

describe('RestoreWizard', () => {
  it('walks archive, selection, target host and confirm, then starts and opens the restore', async () => {
    const user = userEvent.setup();
    const fetchMock = mockApi(wizardRoutes());
    const { history } = renderApp(wizardPath());

    // Archive: the chosen archive with its contents from the run's manifest.
    expect(await screen.findByRole('heading', { name: 'Restore db' })).toBeInTheDocument();
    const contents = await screen.findByRole('table', { name: 'Contents' });
    expect(within(contents).getAllByRole('row').slice(1)).toHaveLength(4);
    expect(screen.getByText(ARCHIVE.name)).toHaveClass('font-mono', 'break-all');
    expect(screen.getByText('offsite')).toBeInTheDocument();
    expect(screen.getByText('3.0 MiB')).toBeInTheDocument();
    expect(stepNames()).toEqual([
      ['Current: Archive', 'step'],
      ['Upcoming: Selection', null],
      ['Upcoming: Target host', null],
      ['Upcoming: Confirm', null],
    ]);

    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(await screen.findByRole('radio', { name: 'Everything' })).toBeChecked();
    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(await screen.findByRole('radio', { name: /web-1/ })).toBeChecked();
    await user.click(screen.getByRole('button', { name: 'Plan the restore' }));

    // Confirm: the plan, then the typed job name starts it.
    for (const line of PLAN.lines) expect(await screen.findByText(line)).toBeInTheDocument();
    const plan = await requestsTo(fetchMock, 'POST /api/v1/restores')[0].clone().json();
    expect(plan).toEqual({
      source_agent: SOURCE,
      job: 'db',
      archive_key: ARCHIVE.key,
      target_id: 't1',
      target_agent: SOURCE,
      selection: { all: true, include_globals: false },
    });
    await user.type(screen.getByLabelText('Type the job name to confirm'), 'db');
    await user.click(screen.getByRole('button', { name: 'Start restore' }));

    await waitFor(() => expect(history.location.pathname).toBe(`/restores/${RESTORE_ID}`));
    const start = await requestsTo(fetchMock, `POST /api/v1/restores/${RESTORE_ID}/start`)[0].clone().json();
    expect(start).toEqual({ confirm: 'db' });
  });

  it('makes the admin acknowledge an unverified archive and sends that consent with the plan', async () => {
    const user = userEvent.setup();
    const fetchMock = mockApi(wizardRoutes({ archives: [{ ...ARCHIVE, verified: false }] }));
    renderApp(wizardPath());

    expect(await screen.findByText(/no record of this archive from its host/)).toBeInTheDocument();
    const next = screen.getByRole('button', { name: 'Next' });
    expect(next).toBeDisabled();
    await user.click(screen.getByRole('checkbox', { name: 'Restore this unverified archive anyway' }));
    expect(next).toBeEnabled();

    await user.click(next);
    await user.click(await screen.findByRole('button', { name: 'Next' }));
    await user.click(await screen.findByRole('button', { name: 'Plan the restore' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/restores')).toHaveLength(1));
    const plan = await requestsTo(fetchMock, 'POST /api/v1/restores')[0].clone().json();
    expect(plan.allow_unverified).toBe(true);
  });

  it('marks the current wizard step', async () => {
    const user = userEvent.setup();
    mockApi(wizardRoutes());
    renderApp(wizardPath());
    await user.click(await screen.findByRole('button', { name: 'Next' }));
    await screen.findByRole('radio', { name: 'Everything' });
    expect(stepNames()).toEqual([
      ['Done: Archive', null],
      ['Current: Selection', 'step'],
      ['Upcoming: Target host', null],
      ['Upcoming: Confirm', null],
    ]);
    const states = within(screen.getByRole('list', { name: 'Restore steps' }))
      .getAllByRole('listitem')
      .map((li) => li.getAttribute('data-state'));
    expect(states).toEqual(['done', 'current', 'upcoming', 'upcoming']);
  });

  it.each([
    ['en', 'Choose an archive'],
    ['de', 'Archiv wählen'],
  ] as const)('shows a placeholder in the archive select (%s)', async (lang, placeholder) => {
    mockApi(wizardRoutes({ archives: [archive({ key: 'db/y', name: 'y' })] }));
    renderApp(wizardPath('target=t1'), { lang });
    const select = await screen.findByRole('combobox', { name: lang === 'en' ? 'Archive' : 'Archiv' });
    expect(select).toHaveTextContent(placeholder);
  });

  it('leaves no key material in storage after a full wizard run', async () => {
    const user = userEvent.setup();
    mockApi(wizardRoutes({ hubKeyKept: false, archives: [archive({ has_manifest: false, run_id: null })] }));
    const ctx = renderApp(wizardPath());
    await user.click(await screen.findByLabelText('Key file'));
    await user.paste(KEY);
    await walkToConfirm(user);
    await screen.findByText(PLAN.lines[0]);
    await user.type(screen.getByLabelText('Type the job name to confirm'), 'db');
    await user.click(screen.getByRole('button', { name: 'Start restore' }));
    await waitFor(() => expect(ctx.history.location.pathname).toBe(`/restores/${RESTORE_ID}`));

    for (const storage of [localStorage, sessionStorage]) {
      const entries = Object.keys(storage).map((k) => [k, storage.getItem(k) ?? ''] as const);
      expect(entries.filter(([k]) => !k.startsWith('hortix.'))).toEqual([]);
      expect(entries.filter(([, v]) => v.includes(KEY) || v.includes(KEY.slice(0, 24)))).toEqual([]);
    }
  });

  it.each([
    ['the archive on the given target', `archive=db%2Fx&target=t2`, 'cold'],
    ['the first match without a target', `archive=db%2Fx`, 'offsite'],
    ['the first match when the target has none', `archive=db%2Fx&target=t9`, 'offsite'],
  ])('preselects %s', async (_, search, target) => {
    const archives = [archive({ key: 'db/y' }), archive({ key: 'db/x', name: 'x' }), archive({ key: 'db/x', name: 'x', target_id: 't2', target_name: 'cold' })];
    mockApi(wizardRoutes({ archives }));
    renderApp(wizardPath(search));
    const details = await screen.findByRole('group', { name: 'Chosen archive' });
    expect(within(details).getByText('x')).toBeInTheDocument();
    expect(within(details).getByText(target)).toBeInTheDocument();
  });

  it('says when the archive is not found and lets the admin pick one', async () => {
    mockApi(wizardRoutes({ archives: [archive({ key: 'db/y', name: 'y' })] }));
    renderApp(wizardPath('archive=db%2Fgone&target=t1'));
    expect(await screen.findByText('The archive db/gone was not found on any target. Please choose an archive.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Next' })).toBeDisabled();
    await chooseOption('Archive', /y on offsite/);
    expect(within(screen.getByRole('group', { name: 'Chosen archive' })).getByText('y')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Next' })).toBeEnabled();
  });

  it.each([
    // hub key kept, manifest known: key field on the archive step, on the confirm step
    [true, true, false, false],
    [true, false, false, false],
    [false, true, false, true],
    [false, false, true, true],
  ])('hub key kept %s, manifest known %s: key field on the archive step %s, on confirm %s', async (kept, known, onArchive, onConfirm) => {
    const user = userEvent.setup();
    mockApi(wizardRoutes({ hubKeyKept: kept, archives: [archive({ has_manifest: known, run_id: null })] }));
    renderApp(wizardPath());
    await screen.findByRole('group', { name: 'Chosen archive' });
    if (!known) expect(screen.getByText(/the target host will read the contents/)).toBeInTheDocument();
    expect(screen.queryByLabelText('Key file') !== null).toBe(onArchive);
    if (onArchive) {
      expect(screen.getByRole('button', { name: 'Next' })).toBeDisabled();
      await user.click(screen.getByLabelText('Key file'));
      await user.paste(KEY);
    }
    await walkToConfirm(user);
    await screen.findByText(PLAN.lines[0]);
    expect(screen.queryByLabelText('Key file') !== null).toBe(onConfirm);
  });

  it('sends an uploaded key with the plan and the start and keeps it out of every cache, the URL and the page', async () => {
    const user = userEvent.setup();
    const fetchMock = mockApi(wizardRoutes({ hubKeyKept: false, archives: [archive({ has_manifest: false, run_id: null })] }));
    const ctx = renderApp(wizardPath());
    await screen.findByLabelText('Key file');
    await user.upload(screen.getByLabelText('Upload the key file'), new File([`# created: 2026-12-01\n${KEY}\n`], 'hub.key', { type: 'text/plain' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Next' })).toBeEnabled());
    await walkToConfirm(user);
    await screen.findByText(PLAN.lines[0]);
    expect(secretPlaces(KEY, ctx)).toEqual([]);

    await user.type(screen.getByLabelText('Type the job name to confirm'), 'db');
    await user.click(screen.getByRole('button', { name: 'Start restore' }));
    await waitFor(() => expect(ctx.history.location.pathname).toBe(`/restores/${RESTORE_ID}`));

    const plan = await requestsTo(fetchMock, 'POST /api/v1/restores')[0].clone().json();
    const start = await requestsTo(fetchMock, `POST /api/v1/restores/${RESTORE_ID}/start`)[0].clone().json();
    expect(plan.key).toContain(KEY);
    expect(start.key).toContain(KEY);
    await waitFor(() => expect(secretPlaces(KEY, ctx)).toEqual([]));
    expect([...document.querySelectorAll('textarea, input')].map((el) => (el as HTMLInputElement).value).filter((v) => v.includes(KEY))).toEqual([]);
  });

  it('asks for the key on a 422 at the key, even when the hub keeps its key', async () => {
    const user = userEvent.setup();
    const fetchMock = mockApi(
      wizardRoutes({
        start: () => problem(422, 'the key could not be read', { errors: [{ location: 'body.key', message: 'the key could not be read' }] }),
      }),
    );
    renderApp(wizardPath());
    await walkToConfirm(user);
    await screen.findByText(PLAN.lines[0]);
    expect(screen.queryByLabelText('Key file')).not.toBeInTheDocument();
    await user.type(screen.getByLabelText('Type the job name to confirm'), 'db');
    await user.click(screen.getByRole('button', { name: 'Start restore' }));

    const field = await screen.findByLabelText('Key file');
    expect(field).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByText('the key could not be read')).toBeInTheDocument();
    await user.click(field);
    await user.paste(KEY);
    await user.click(screen.getByRole('button', { name: 'Start restore' }));
    await waitFor(() => expect(requestsTo(fetchMock, `POST /api/v1/restores/${RESTORE_ID}/start`)).toHaveLength(2));
    expect((await requestsTo(fetchMock, `POST /api/v1/restores/${RESTORE_ID}/start`)[1].clone().json()).key).toBe(KEY);
  });
});
