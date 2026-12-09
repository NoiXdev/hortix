import type { TFunction } from '../../i18n/types.ts';

type Retention = { keep_last: number; keep_daily: number; keep_weekly: number; keep_monthly: number };

/** retentionText summarises a policy's retention: "Daily 7, Weekly 4", or
 *  "Keep everything" when every rule is 0. */
export function retentionText(r: Retention, t: TFunction): string {
  const parts = [
    r.keep_last > 0 && t('jobPage.policy.keep.last', { n: r.keep_last }),
    r.keep_daily > 0 && t('jobPage.policy.keep.daily', { n: r.keep_daily }),
    r.keep_weekly > 0 && t('jobPage.policy.keep.weekly', { n: r.keep_weekly }),
    r.keep_monthly > 0 && t('jobPage.policy.keep.monthly', { n: r.keep_monthly }),
  ].filter(Boolean);
  return parts.length > 0 ? parts.join(', ') : t('jobPage.policy.retentionNone');
}
