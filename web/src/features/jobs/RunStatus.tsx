import { useT } from '../../i18n/useT.ts';
import type { Job } from './sortJobs.ts';

export type RunStatusValue = NonNullable<Job['last_run']>['status'];

const COLOR: Record<RunStatusValue, string> = {
  running: 'text-muted',
  ok: 'text-ok',
  partial: 'text-warn',
  failed: 'text-fail',
  skipped_busy: 'text-warn',
  missed: 'text-fail',
};

/** RunStatus is a run's status word in its status colour. */
export function RunStatus({ status }: { status: RunStatusValue }) {
  const t = useT();
  return <span className={COLOR[status]}>{t(`jobs.runStatus.${status}`)}</span>;
}
