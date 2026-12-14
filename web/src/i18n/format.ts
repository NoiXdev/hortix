import { useContext, useMemo } from 'react';
import { I18nContext } from './context.ts';
import type { Lang } from './types.ts';

type DateInput = Date | string;

const toDate = (d: DateInput) => (d instanceof Date ? d : new Date(d));

const BYTE_UNITS = ['KiB', 'MiB', 'GiB', 'TiB', 'PiB'];

// The rounding formatBytes shows, so the unit is chosen on the shown value.
const round1 = (v: number) => Math.round(v * 10) / 10;

/** formatBytes writes a size in binary units with one decimal: "512 B",
 *  "1.5 KiB", "3.2 GiB". A value that rounds to 1024 moves to the next unit
 *  ("1.0 MiB", not "1024.0 KiB"); no thousands separator. */
export function formatBytes(n: number, lang: Lang = 'en'): string {
  if (Math.abs(n) < 1024) return `${n} B`;
  let value = n / 1024;
  let unit = 0;
  while (Math.abs(round1(value)) >= 1024 && unit < BYTE_UNITS.length - 1) {
    value /= 1024;
    unit++;
  }
  const number = value.toLocaleString(lang, { minimumFractionDigits: 1, maximumFractionDigits: 1, useGrouping: false });
  return `${number} ${BYTE_UNITS[unit]}`;
}

const pad = (n: number, width = 2) => String(Math.abs(n)).padStart(width, '0');

/** formatDateTime is the ISO 8601 timestamp in the browser's zone, with
 * its offset: "2026-12-09T14:03:12+01:00". */
export function formatDateTime(date: DateInput): string {
  const d = toDate(date);
  const offset = -d.getTimezoneOffset();
  const sign = offset >= 0 ? '+' : '-';
  return (
    `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}` +
    `T${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}` +
    `${sign}${pad(Math.floor(Math.abs(offset) / 60))}:${pad(Math.abs(offset) % 60)}`
  );
}

/** formatTime is the time of day of `date` in the browser's zone:
 * "14:03:12". Show formatDateTime(date) next to it as the title. */
export function formatTime(date: DateInput): string {
  const d = toDate(date);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

/** useFormat binds the formatters to the active language. */
export function useFormat() {
  const { lang } = useContext(I18nContext);
  return useMemo(
    () => ({
      bytes: (n: number) => formatBytes(n, lang),
      dateTime: formatDateTime,
    }),
    [lang],
  );
}
