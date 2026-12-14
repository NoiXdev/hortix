import { describe, expect, it } from 'vitest';
import { POLL_MS } from '../../lib/queryClient.ts';
import { isActive, restorePollMs, stepState, type RestoreState, type StepState } from './restoreState.ts';

describe('restoreState', () => {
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

  it.each<[RestoreState, StepState[]]>([
    ['running', ['done', 'done', 'active']],
    ['finished', ['done', 'done', 'done']],
    ['failed', ['done', 'done', 'failed']],
    ['interrupted', ['done', 'done', 'failed']],
    ['planned', ['done', 'done', 'unknown']],
  ])('gives the steps of a %s restore the states %j', (state, states) => {
    expect([0, 1, 2].map((i) => stepState(i, 3, state))).toEqual(states);
  });
});
