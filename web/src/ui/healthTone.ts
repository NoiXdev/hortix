import type { StateTone } from '@noix-dev/brix-react';

export type Health = 'ok' | 'warning' | 'failed' | 'unknown';

/** HEALTH_TONE is a health in Brix's own state tones, for every Brix part
 *  that takes one (a Badge, a StatTile's state). Gold (the brand) is never
 *  a status tone. */
export const HEALTH_TONE: Record<Health, StateTone> = {
  ok: 'success',
  warning: 'warning',
  failed: 'danger',
  unknown: 'neutral',
};
