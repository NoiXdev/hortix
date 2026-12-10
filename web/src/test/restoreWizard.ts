import { screen } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { json, signedIn, type MockHandler } from './api.ts';
import { agent, archive, job, restoreView, RESTORE_ID } from './fixtures.ts';
import type { components } from '../api/schema';

// Shared set-up of the restore wizard tests: the job `db` on host web-1
// (SOURCE), one archive on target t1 made by run RUN_ID, and a plan that is
// planned at once.

type Schemas = components['schemas'];

export const SOURCE = '11111111-1111-4111-8111-111111111111';
export const OTHER = '55555555-5555-4555-8555-555555555555';
export const RUN_ID = '66666666-6666-4666-8666-666666666666';
export const KEY = 'AGE-SECRET-KEY-1WIZARDTESTKEYQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQ';

export const ENTRIES: Schemas['EntryView'][] = [
  { kind: 'db', service: 'pg', name: 'app', path: 'db/pg/app.sql', size: 2048 },
  { kind: 'db-globals', service: 'pg', name: '_globals', path: 'db/pg/_globals.sql', size: 100 },
  { kind: 'volume', service: 'pg', name: 'data', path: 'volumes/pg/data', size: 4096 },
  { kind: 'path', service: 'web', name: '/srv/www', path: 'paths/web/srv__www', size: 512 },
];

// The plan as the host describes it (internal/restore/plan.go Describe):
// the stops first, then one line per step, then the skipped entries.
export const PLAN = {
  lines: [
    'will stop db-pg-1 during the restore',
    'will DROP and recreate database app in db-pg-1 (open connections to it are terminated first)',
    'will replace contents of /var/lib/postgresql/data in db-pg-1',
    'will skip paths/web/srv__www: no matching container',
  ],
  stop: ['db-pg-1'],
  unmapped: ['paths/web/srv__www'],
};

export const ARCHIVE = archive({ run_id: RUN_ID });

export const wizardPath = (search = `archive=${encodeURIComponent(ARCHIVE.key)}&target=t1`) => `/jobs/${SOURCE}/db/restore?${search}`;

export interface WizardOptions {
  archives?: Schemas['ArchiveView'][];
  hubKeyKept?: boolean;
  entries?: Schemas['EntryView'][] | null;
  /** The hosts; a function is asked on every request (a host that goes offline). */
  agents?: Schemas['AgentView'][] | (() => Schemas['AgentView'][]);
  jobs?: Schemas['JobView'][];
  restore?: () => Schemas['RestoreView'];
  plan?: MockHandler;
  start?: MockHandler;
}

/** wizardRoutes mocks every request of the wizard and of the restore page
 *  it opens; override what a test is about. */
export function wizardRoutes(o: WizardOptions = {}): Record<string, MockHandler> {
  const hubKeyKept = o.hubKeyKept ?? true;
  const entries = o.entries === undefined ? ENTRIES : o.entries;
  const restore = o.restore ?? (() => restoreView({ state: 'planned', plan: PLAN, hub_key_kept: hubKeyKept, started_at: null }));
  return {
    ...signedIn('admin'),
    [`GET /api/v1/jobs/${SOURCE}/db/archives`]: () => json({ archives: o.archives ?? [ARCHIVE], hub_key_kept: hubKeyKept, target_errors: [] }),
    [`GET /api/v1/runs/${RUN_ID}`]: () =>
      json({
        agent_id: SOURCE,
        archive_name: ARCHIVE.name,
        finished_at: '2026-12-09T03:00:42Z',
        id: RUN_ID,
        job: 'db',
        received_at: '2026-12-09T03:00:43Z',
        result: { error: '', problems: [], steps: [], targets: [], warnings: [], manifest: entries ? { format: 1, entries } : undefined },
        size_bytes: ARCHIVE.size_bytes,
        started_at: '2026-12-09T03:00:00Z',
        status: 'ok',
        trigger: 'schedule',
      }),
    'GET /api/v1/jobs': () => json({ jobs: o.jobs ?? [job()] }),
    'GET /api/v1/agents': () => json({ agents: typeof o.agents === 'function' ? o.agents() : (o.agents ?? [agent()]) }),
    'POST /api/v1/restores': o.plan ?? (() => json({ id: RESTORE_ID }, 202)),
    [`GET /api/v1/restores/${RESTORE_ID}`]: () => json(restore()),
    [`POST /api/v1/restores/${RESTORE_ID}/start`]: o.start ?? (() => json(restoreView({ state: 'running' }), 202)),
  };
}

/** walkToConfirm goes from the archive step to the confirm step with the
 *  defaults (everything, the source host). */
export async function walkToConfirm(user: UserEvent) {
  await user.click(await screen.findByRole('button', { name: 'Next' }));
  await user.click(await screen.findByRole('button', { name: 'Next' }));
  await user.click(await screen.findByRole('button', { name: 'Plan the restore' }));
}
