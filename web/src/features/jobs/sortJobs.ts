import type { components } from '../../api/schema';

export type Job = components['schemas']['JobView'];

const RANK: Record<Job['health'], number> = { failed: 0, warning: 1, unknown: 2, ok: 3 };

/** sortJobs orders jobs failed first, then warning, unknown and ok; within a
 *  group by host name, then job name. Returns a new array. */
export function sortJobs(jobs: readonly Job[]): Job[] {
  return [...jobs].sort(
    (a, b) => RANK[a.health] - RANK[b.health] || a.agent_name.localeCompare(b.agent_name) || a.name.localeCompare(b.name),
  );
}
