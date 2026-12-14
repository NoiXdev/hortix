import { RelativeTime } from '@noix-dev/brix-react';
import { useLang } from '../i18n/useT.ts';

/**
 * Time words a moment against the clock ("5 min. ago", "in 2 hr.") in the
 * UI language, in mono; hovering it shows the exact time. `now` is for tests.
 * It is Brix's RelativeTime with the Hortix language bound, so each call
 * site need not pass the locale.
 */
export function Time({ date, now }: { date: Date | string; now?: Date }) {
  const { lang } = useLang();
  return <RelativeTime datetime={date} now={now} locale={lang} focusable={false} className="font-mono text-sm" />;
}
