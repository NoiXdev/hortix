import type { Catalogue } from '../types.ts';

export const deFormat: Catalogue['format'] = {
  justNow: 'gerade eben',
  soon: 'gleich',
  secondsAgo: 'vor {n} s',
  minutesAgo: 'vor {n} min',
  hoursAgo: 'vor {n} h',
  daysAgo: 'vor {n} d',
  inSeconds: 'in {n} s',
  inMinutes: 'in {n} min',
  inHours: 'in {n} h',
  inDays: 'in {n} d',
};
