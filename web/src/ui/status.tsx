import { Badge, type StateTone } from '@noix-dev/brix-react';
import type { components } from '../api/schema';
import { useT } from '../i18n/useT.ts';

export type Health = 'ok' | 'warning' | 'failed' | 'unknown';

// Brix's own state tones. Gold (the brand) is never a status tone.
const TONE: Record<Health, StateTone> = {
  ok: 'success',
  warning: 'warning',
  failed: 'danger',
  unknown: 'neutral',
};

/** StatusBadge shows a job's health as a Brix Badge with a state tone and
 *  its dot. `label` replaces the health word where a status has its own (a
 *  notification delivery: sent, retrying, failed). */
export function StatusBadge({ health, label }: { health: Health; label?: string }) {
  const t = useT();
  return (
    <Badge tone={TONE[health]} dot>
      {label ?? t(`status.${health}`)}
    </Badge>
  );
}

export type RunStatusValue = components['schemas']['RunView']['status'];

// A run's status in the tone of the health it gives its job; a running
// run has none yet. A missed run is a failure.
const RUN_HEALTH: Record<RunStatusValue, Health> = {
  running: 'unknown',
  ok: 'ok',
  partial: 'warning',
  failed: 'failed',
  skipped_busy: 'warning',
  missed: 'failed',
};

/** RunStatusBadge shows a run's status as a StatusBadge in the tone of
 *  the job health that status gives (missed in the failed tone). `label`
 *  replaces the status word where there is more to say ("Missed: expected
 *  at …"). */
export function RunStatusBadge({ status, label }: { status: RunStatusValue; label?: string }) {
  const t = useT();
  return <StatusBadge health={RUN_HEALTH[status]} label={label ?? t(`jobs.runStatus.${status}`)} />;
}

export type RestoreStateValue = components['schemas']['RestoreView']['state'];

// A restore's state in a status colour. planning and running are in
// progress (warning), a planned one waits for the admin (unknown). The
// three ways to end badly share the failed colour; the page text tells
// them apart.
const RESTORE_HEALTH: Record<RestoreStateValue, Health> = {
  planning: 'warning',
  planned: 'unknown',
  plan_failed: 'failed',
  running: 'warning',
  finished: 'ok',
  failed: 'failed',
  interrupted: 'failed',
};

/** RestoreStateBadge shows a restore's state in its status colour. */
export function RestoreStateBadge({ state }: { state: RestoreStateValue }) {
  const t = useT();
  return <StatusBadge health={RESTORE_HEALTH[state]} label={t(`restores.state.${state}`)} />;
}
