import { describe, expect, it } from 'vitest';
import { POLL_MS } from '../../lib/queryClient.ts';
import { isActive, restoreHealth, restorePollMs, type RestoreState } from './restoreState.ts';

describe('restoreState', () => {
  it.each<[RestoreState, string]>([
    ['planning', 'warning'],
    ['planned', 'unknown'],
    ['plan_failed', 'failed'],
    ['running', 'warning'],
    ['finished', 'ok'],
    ['failed', 'failed'],
    ['interrupted', 'failed'],
  ])('maps %s to %s', (state, health) => {
    expect(restoreHealth(state)).toBe(health);
  });

  it.each<[RestoreState | undefined, number | false, boolean]>([
    ['planning', 2000, true],
    ['running', 2000, true],
    ['planned', POLL_MS, false],
    ['finished', false, false],
    ['failed', false, false],
    ['plan_failed', false, false],
    ['interrupted', false, false],
    [undefined, POLL_MS, false],
  ])('polls %s every %s ms', (state, ms, active) => {
    expect(restorePollMs(state)).toBe(ms);
    expect(isActive(state)).toBe(active);
  });
});
