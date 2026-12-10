import type { components } from '../../api/schema';
import { fieldIssues } from '../../api/fieldErrors.ts';

type Schemas = components['schemas'];
export type Archive = Schemas['ArchiveView'];
export type Entry = Schemas['EntryView'];
export type SelectionBody = Schemas['SelectionInput'];

/** The four steps of the restore wizard, in order. */
export const STEPS = ['archive', 'selection', 'target', 'confirm'] as const;
export type Step = (typeof STEPS)[number];

/** archiveId names one archive of the listing: the same key can be on
 *  several targets. */
export const archiveId = (a: Pick<Archive, 'key' | 'target_id'>): string => `${a.target_id}\n${a.key}`;

/**
 * preselect is the archive the wizard opens with, from the search params:
 * the archive with `key` on `target`, else (no target given, or that target
 * has no such archive) the first archive with `key` in listing order.
 * `notFound` says a key was asked for that the listing does not have.
 */
export function preselect(archives: readonly Archive[], key: string | undefined, target: string | undefined): { archive: Archive | undefined; notFound: boolean } {
  if (!key) return { archive: undefined, notFound: false };
  const archive = archives.find((a) => a.key === key && a.target_id === target) ?? archives.find((a) => a.key === key);
  return { archive, notFound: archive === undefined };
}

const ENTRY_KINDS: ReadonlySet<string> = new Set(['db', 'db-globals', 'volume', 'path']);

function isEntry(v: unknown): v is Entry {
  if (v === null || typeof v !== 'object') return false;
  const e = v as Record<string, unknown>;
  return typeof e.kind === 'string' && ENTRY_KINDS.has(e.kind) && typeof e.path === 'string' && typeof e.service === 'string';
}

/** manifestEntries reads the entries of an archive manifest as a run's
 *  result carries it; null when it holds none that can be read. */
export function manifestEntries(manifest: unknown): Entry[] | null {
  if (manifest === null || typeof manifest !== 'object') return null;
  const raw = (manifest as { entries?: unknown }).entries;
  if (!Array.isArray(raw)) return null;
  const entries = raw.filter(isEntry).map((e) => ({
    kind: e.kind,
    service: e.service,
    name: typeof e.name === 'string' ? e.name : '',
    path: e.path,
    size: typeof e.size === 'number' ? e.size : 0,
  }));
  return entries.length > 0 ? entries : null;
}

/** What the admin chose to restore: everything, or the ticked entries. */
export interface Selection {
  mode: 'all' | 'paths';
  /** Ticked entry paths (never a db-globals entry). */
  paths: string[];
  /** Also restore the database roles (the db-globals entries). */
  includeGlobals: boolean;
}

export const EVERYTHING: Selection = { mode: 'all', paths: [], includeGlobals: false };

/** hasGlobals: the archive holds database roles, so the wizard offers them. */
export const hasGlobals = (entries: readonly Entry[] | null): boolean => (entries ?? []).some((e) => e.kind === 'db-globals');

/**
 * selectionBody is the `selection` of POST /restores. Everything is
 * `{all, include_globals}`. Chosen entries are `{paths}`; with the roles
 * they add the db-globals entries of the services whose database dump is
 * ticked, and of no other: a globals entry restores into its service's
 * database server and may overwrite role passwords there (the host only
 * restores a listed globals entry with include_globals). Roles are only
 * sent when the archive has them.
 */
export function selectionBody(sel: Selection, entries: readonly Entry[] | null): SelectionBody {
  if (sel.mode === 'all' || entries === null) return { all: true, include_globals: hasGlobals(entries) && sel.includeGlobals };
  const servers = new Set(entries.filter((e) => e.kind === 'db' && sel.paths.includes(e.path)).map((e) => e.service));
  const globalPaths = sel.includeGlobals ? entries.filter((e) => e.kind === 'db-globals' && servers.has(e.service)).map((e) => e.path) : [];
  return { paths: [...sel.paths, ...globalPaths], include_globals: globalPaths.length > 0 };
}

/** selectionReady: the selection names something to restore. */
export function selectionReady(sel: Selection, entries: readonly Entry[] | null): boolean {
  return sel.mode === 'all' || entries === null || sel.paths.length > 0;
}

/** groupByService lists the selectable entries (no db-globals) per service,
 *  in archive order. */
export function groupByService(entries: readonly Entry[]): Array<[service: string, entries: Entry[]]> {
  const groups = new Map<string, Entry[]>();
  for (const e of entries) {
    if (e.kind === 'db-globals') continue;
    groups.set(e.service, [...(groups.get(e.service) ?? []), e]);
  }
  return [...groups];
}

/** A host the restore can (or, with a reason, cannot) be written to. */
export interface HostOption {
  id: string;
  name: string;
  source: boolean;
  disabled: 'revoked' | 'offline' | null;
}

interface JobLike {
  agent_id: string;
  agent_name: string;
  name: string;
  present: boolean;
}

interface AgentLike {
  id: string;
  name: string;
  online: boolean;
  revoked: boolean;
}

/**
 * hostOptions lists the hosts on which a job named `job` is present, the
 * source host first, then by name. A revoked or offline host is listed but
 * disabled, with that reason (revoked wins); a host the agent list does not
 * know is offline.
 */
export function hostOptions(jobs: readonly JobLike[], agents: readonly AgentLike[], job: string, source: string): HostOption[] {
  const byId = new Map(agents.map((a) => [a.id, a]));
  const options = jobs
    .filter((j) => j.name === job && j.present)
    .map((j): HostOption => {
      const a = byId.get(j.agent_id);
      return {
        id: j.agent_id,
        name: a?.name ?? j.agent_name,
        source: j.agent_id === source,
        disabled: a?.revoked ? 'revoked' : a?.online ? null : 'offline',
      };
    });
  return options.sort((x, y) => Number(y.source) - Number(x.source) || x.name.localeCompare(y.name));
}

/** defaultHost is the source host when it can be restored to, else none. */
export const defaultHost = (options: readonly HostOption[]): string | null => options.find((o) => o.source && !o.disabled)?.id ?? null;

/** needsKeyToPlan: the hub has neither its own key nor the archive's
 *  contents, so the host can only plan with an uploaded key. */
export const needsKeyToPlan = (hubKeyKept: boolean, archive: Pick<Archive, 'has_manifest'>): boolean => !hubKeyKept && !archive.has_manifest;

/**
 * requestIssues sorts the error of POST /restores or POST /restores/{id}/start:
 * a 422 on `body.key` or `body.confirm` belongs to that field; anything
 * else (another 422 location such as `body.job`, a 409, a network failure)
 * is shown as a whole with the API's detail.
 */
export function requestIssues(err: unknown): { key: string | null; confirm: string | null; general: unknown } {
  const issues = fieldIssues(err, ['key', 'confirm']);
  return {
    key: issues.fields.key ?? null,
    confirm: issues.fields.confirm ?? null,
    general: issues.unplaced ? err : null,
  };
}
