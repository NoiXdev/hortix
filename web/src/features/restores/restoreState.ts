import type { components } from '../../api/schema';
import { POLL_MS } from '../../lib/queryClient.ts';

export type RestoreState = components['schemas']['RestoreView']['state'];
export type RestoreStage = components['schemas']['RestoreStepView']['stage'];

/** How often a restore that is planning or running is refetched. */
export const RESTORE_POLL_MS = 2_000;

/** isActive: the restore is still being worked on by the hub or the host. */
export const isActive = (state: RestoreState | undefined): boolean => state === 'planning' || state === 'running';

/** restorePollMs is the refetch interval for one restore: 2 s while it is
 *  planning or running, the usual 15 s until it is known, none once it
 *  ended or waits for the admin. */
export function restorePollMs(state: RestoreState | undefined): number | false {
  if (isActive(state)) return RESTORE_POLL_MS;
  return state === undefined || state === 'planned' ? POLL_MS : false;
}

/** Where one reported step of a restore stands. */
export type StepState = 'done' | 'active' | 'failed' | 'unknown';

/**
 * stepState says where the step at `index` of `count` reported steps
 * stands: every step before the last is done (a later one arrived); the
 * last is still active while the restore runs, done once it finished, and
 * the step the restore failed or was interrupted in otherwise. The agent
 * coalesces progress, so "the last" is the last one that arrived.
 */
export function stepState(index: number, count: number, state: RestoreState): StepState {
  if (index < count - 1) return 'done';
  switch (state) {
    case 'running':
      return 'active';
    case 'finished':
      return 'done';
    case 'failed':
    case 'interrupted':
      return 'failed';
    default:
      return 'unknown';
  }
}
