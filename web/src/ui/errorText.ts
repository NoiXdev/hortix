import { ApiError, problemMessage } from '../api/problem.ts';
import type { TFunction } from '../i18n/types.ts';

/** errorText is the sentence to show for any failed request: the problem
 *  detail of an API answer, or the catalogue's text for a hub that cannot
 *  be reached or an unexpected failure. */
export function errorText(err: unknown, t: TFunction): string {
  if (err instanceof ApiError) return problemMessage(err, t('common.errors.unexpected'));
  if (err instanceof TypeError) return t('common.errors.network');
  return t('common.errors.unexpected');
}
