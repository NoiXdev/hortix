import { describe, expect, it } from 'vitest';
import { ApiError } from '../../api/problem.ts';
import { archive } from '../../test/fixtures.ts';
import {
  defaultHost,
  EVERYTHING,
  groupByService,
  hostOptions,
  manifestEntries,
  needsKeyToPlan,
  preselect,
  requestIssues,
  selectionBody,
  selectionReady,
  type Entry,
  type Selection,
} from './wizardModel.ts';

const entry = (kind: Entry['kind'], service: string, path: string, size = 10): Entry => ({ kind, service, name: path, path, size });
const ENTRIES: Entry[] = [
  entry('db', 'pg', 'db/pg/app.sql'),
  entry('db-globals', 'pg', 'db/pg/_globals.sql'),
  entry('volume', 'pg', 'volumes/pg/data'),
  entry('path', 'web', 'paths/web/srv__www'),
];
const NO_GLOBALS = ENTRIES.filter((e) => e.kind !== 'db-globals');

describe('preselect', () => {
  const listing = [
    archive({ key: 'db/a', target_id: 't1' }),
    archive({ key: 'db/b', target_id: 't1' }),
    archive({ key: 'db/b', target_id: 't2' }),
  ];

  it.each([
    ['the key on the given target', 'db/b', 't2', 't2'],
    ['the first match when no target is given', 'db/b', undefined, 't1'],
    ['the first match when the target has no such archive', 'db/a', 't2', 't1'],
  ])('picks %s', (_, key, target, want) => {
    const got = preselect(listing, key, target);
    expect(got.notFound).toBe(false);
    expect(got.archive?.key).toBe(key);
    expect(got.archive?.target_id).toBe(want);
  });

  it('says an unknown key is not found and that no key is nothing asked', () => {
    expect(preselect(listing, 'db/gone', 't1')).toEqual({ archive: undefined, notFound: true });
    expect(preselect(listing, undefined, undefined)).toEqual({ archive: undefined, notFound: false });
  });
});

describe('manifestEntries', () => {
  it.each([
    ['no manifest', null, null],
    ['no entries', { format: 1 }, null],
    ['an empty list', { entries: [] }, null],
    ['an unknown kind', { entries: [{ kind: 'blob', service: 's', path: 'p' }] }, null],
  ])('is null for %s', (_, manifest, want) => {
    expect(manifestEntries(manifest)).toEqual(want);
  });

  it('reads the entries and drops the fields the wizard does not show', () => {
    const manifest = { entries: [{ kind: 'volume', service: 'pg', name: 'data', path: 'volumes/pg/data', size: 42, sha256: 'x' }] };
    expect(manifestEntries(manifest)).toEqual([{ kind: 'volume', service: 'pg', name: 'data', path: 'volumes/pg/data', size: 42 }]);
  });
});

describe('selectionBody', () => {
  it.each<[string, Selection, Entry[] | null, object]>([
    ['everything', EVERYTHING, ENTRIES, { all: true, include_globals: false }],
    ['everything with roles', { ...EVERYTHING, includeGlobals: true }, ENTRIES, { all: true, include_globals: true }],
    ['roles the archive does not have', { ...EVERYTHING, includeGlobals: true }, NO_GLOBALS, { all: true, include_globals: false }],
    ['everything without a manifest', { mode: 'paths', paths: ['x'], includeGlobals: true }, null, { all: true, include_globals: false }],
    ['chosen entries', { mode: 'paths', paths: ['volumes/pg/data'], includeGlobals: false }, ENTRIES, { paths: ['volumes/pg/data'], include_globals: false }],
    [
      'chosen entries with roles',
      { mode: 'paths', paths: ['db/pg/app.sql'], includeGlobals: true },
      ENTRIES,
      { paths: ['db/pg/app.sql', 'db/pg/_globals.sql'], include_globals: true },
    ],
  ])('sends %s', (_, sel, entries, want) => {
    expect(selectionBody(sel, entries)).toEqual(want);
  });

  // Roles with chosen entries: only those of a database server whose
  // database is ticked, never another server's.
  const TWO_SERVERS: Entry[] = [
    ...ENTRIES,
    entry('db', 'pg2', 'db/pg2/crm.sql'),
    entry('db-globals', 'pg2', 'db/pg2/_globals.sql'),
  ];
  it.each<[string, string[], object]>([
    ['the ticked server', ['db/pg2/crm.sql'], { paths: ['db/pg2/crm.sql', 'db/pg2/_globals.sql'], include_globals: true }],
    ['both ticked servers', ['db/pg/app.sql', 'db/pg2/crm.sql'], { paths: ['db/pg/app.sql', 'db/pg2/crm.sql', 'db/pg/_globals.sql', 'db/pg2/_globals.sql'], include_globals: true }],
    ['no server for a volume of a database service', ['volumes/pg/data'], { paths: ['volumes/pg/data'], include_globals: false }],
    ['no server for a path', ['paths/web/srv__www'], { paths: ['paths/web/srv__www'], include_globals: false }],
  ])('adds the roles of %s', (_, paths, want) => {
    expect(selectionBody({ mode: 'paths', paths, includeGlobals: true }, TWO_SERVERS)).toEqual(want);
  });

  it.each<[Selection, Entry[] | null, boolean]>([
    [EVERYTHING, ENTRIES, true],
    [{ mode: 'paths', paths: [], includeGlobals: false }, ENTRIES, false],
    [{ mode: 'paths', paths: [], includeGlobals: true }, ENTRIES, false],
    [{ mode: 'paths', paths: ['volumes/pg/data'], includeGlobals: false }, ENTRIES, true],
  ])('is ready for %j', (sel, entries, want) => {
    expect(selectionReady(sel, entries)).toBe(want);
  });
});

describe('groupByService', () => {
  it('groups the selectable entries per service in archive order, without roles', () => {
    expect(groupByService(ENTRIES).map(([s, es]) => [s, es.map((e) => e.path)])).toEqual([
      ['pg', ['db/pg/app.sql', 'volumes/pg/data']],
      ['web', ['paths/web/srv__www']],
    ]);
  });
});

describe('hostOptions', () => {
  const jobs = [
    { agent_id: 'a1', agent_name: 'web-1', name: 'db', present: true },
    { agent_id: 'a2', agent_name: 'zeta', name: 'db', present: true },
    { agent_id: 'a3', agent_name: 'gone', name: 'db', present: true },
    { agent_id: 'a4', agent_name: 'alpha', name: 'db', present: true },
    { agent_id: 'a5', agent_name: 'other', name: 'web', present: true },
    { agent_id: 'a6', agent_name: 'old', name: 'db', present: false },
  ];
  const agents = [
    { id: 'a1', name: 'web-1', online: true, revoked: false },
    { id: 'a2', name: 'zeta', online: false, revoked: false },
    { id: 'a3', name: 'gone', online: true, revoked: true },
    { id: 'a4', name: 'alpha', online: true, revoked: false },
    { id: 'a5', name: 'other', online: true, revoked: false },
    { id: 'a6', name: 'old', online: true, revoked: false },
  ];

  it('lists the hosts with the job present, the source first, offline and revoked disabled', () => {
    expect(hostOptions(jobs, agents, 'db', 'a1')).toEqual([
      { id: 'a1', name: 'web-1', source: true, disabled: null },
      { id: 'a4', name: 'alpha', source: false, disabled: null },
      { id: 'a3', name: 'gone', source: false, disabled: 'revoked' },
      { id: 'a2', name: 'zeta', source: false, disabled: 'offline' },
    ]);
  });

  it.each([
    ['an eligible source', 'a1', 'a1'],
    ['a revoked source', 'a3', null],
    ['an offline source', 'a2', null],
  ])('defaults to the source host for %s', (_, source, want) => {
    expect(defaultHost(hostOptions(jobs, agents, 'db', source))).toBe(want);
  });
});

describe('needsKeyToPlan', () => {
  it.each([
    [true, true, false],
    [true, false, false],
    [false, true, false],
    [false, false, true],
  ])('hub key kept %s, manifest known %s: %s', (kept, known, want) => {
    expect(needsKeyToPlan(kept, { has_manifest: known })).toBe(want);
  });
});

describe('requestIssues', () => {
  const unprocessable = (location: string, message: string) =>
    new ApiError(422, { status: 422, detail: message, errors: [{ location, message }] });

  it.each([
    ['the key', unprocessable('body.key', 'the key could not be read'), { key: 'the key could not be read', confirm: null, general: false }],
    ['the confirmation', unprocessable('body.confirm', 'type the job name to confirm'), { key: null, confirm: 'type the job name to confirm', general: false }],
    ['the job', unprocessable('body.job', 'the job is no longer on the host'), { key: null, confirm: null, general: true }],
    ['a conflict', new ApiError(409, { status: 409, detail: 'agent offline' }), { key: null, confirm: null, general: true }],
  ])('places an error on %s', (_, err, want) => {
    const got = requestIssues(err);
    expect({ key: got.key, confirm: got.confirm, general: got.general === err }).toEqual(want);
  });
});
