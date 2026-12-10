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
