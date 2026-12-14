import { describe, expect, it } from 'vitest';
import { formatBytes, formatDateTime, formatTime } from './format.ts';

describe('formatBytes', () => {
  it.each([
    [0, '0 B'],
    [1023, '1023 B'],
    [1024, '1.0 KiB'],
    [1536, '1.5 KiB'],
    [5 * 1024 ** 2, '5.0 MiB'],
    [3.25 * 1024 ** 3, '3.3 GiB'],
    [2 * 1024 ** 4, '2.0 TiB'],
    // Rounding up to 1024 moves to the next unit.
    [1023.95 * 1024, '1.0 MiB'],
    [1024 ** 2 - 1, '1.0 MiB'],
    [1023.94 * 1024, '1023.9 KiB'],
    // Beyond the largest unit: no thousands separator.
    [2048 * 1024 ** 5, '2048.0 PiB'],
  ])('%d bytes is %s', (n, want) => {
    expect(formatBytes(n)).toBe(want);
  });

  it('uses the German decimal comma', () => {
    expect(formatBytes(1536, 'de')).toBe('1,5 KiB');
    expect(formatBytes(2048 * 1024 ** 5, 'de')).toBe('2048,0 PiB');
  });
});

describe('formatDateTime', () => {
  it('is the ISO timestamp in the browser zone, with its offset', () => {
    const local = new Date(2026, 11, 9, 14, 3, 12);
    expect(formatDateTime(local)).toMatch(/^2026-12-09T14:03:12[+-]\d{2}:\d{2}$/);
  });

  it('keeps the instant', () => {
    const iso = '2026-12-09T11:55:07Z';
    expect(new Date(formatDateTime(iso)).getTime()).toBe(new Date(iso).getTime());
  });
});

describe('formatTime', () => {
  it('is the time of day in the browser zone', () => {
    expect(formatTime(new Date(2026, 11, 9, 4, 3, 2))).toBe('04:03:02');
    expect(formatTime(new Date(2026, 11, 9, 23, 59, 59))).toBe('23:59:59');
  });

  it('accepts an ISO string', () => {
    const iso = '2026-12-09T11:55:07Z';
    expect(formatTime(iso)).toBe(formatDateTime(iso).slice(11, 19));
  });
});
