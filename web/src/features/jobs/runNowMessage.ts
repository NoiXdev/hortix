import { isApiError } from '../../api/problem.ts';
import type { TFunction } from '../../i18n/types.ts';
import { errorText } from '../../ui/errorText.ts';

// The details of the hub's run-now answers (internal/api/jobs.go, runNow).
// Both are 409s, so the detail tells them apart; change them together with
// the Go strings.
export const RUN_NOW_AGENT_OFFLINE = 'agent offline';
export const RUN_NOW_NO_POLICY = 'no policy applies to the job';

/** runNowMessage is the sentence for a failed run-now: the catalogue's text
 *  for an offline agent (409), a job without a policy (409) and an unknown
 *  delivery (504); any other failure shows its problem detail. */
export function runNowMessage(err: unknown, t: TFunction): string {
  if (isApiError(err, 409) && err.detail === RUN_NOW_AGENT_OFFLINE) return t('jobPage.runNow.offline');
  if (isApiError(err, 409) && err.detail === RUN_NOW_NO_POLICY) return t('jobPage.runNow.noPolicy');
  if (isApiError(err, 504)) return t('jobPage.runNow.unknown');
  return errorText(err, t);
}
