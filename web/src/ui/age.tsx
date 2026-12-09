import { formatDateTime, useFormat } from '../i18n/format.ts';

/** Age shows how long ago (or ahead) `date` is, in mono, with the absolute
 *  ISO timestamp as its tooltip. `now` is for tests. */
export function Age({ date, now }: { date: Date | string; now?: Date }) {
  const format = useFormat();
  const iso = formatDateTime(date);
  return (
    <time dateTime={iso} title={iso} className="font-mono text-sm">
      {format.age(date, now)}
    </time>
  );
}
