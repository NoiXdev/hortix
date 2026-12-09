import { describe, expect, it } from 'vitest';
import { refLinks } from './refs.ts';

const agents = [
  { id: 'a-1', name: 'web-1' },
  { id: 'a-2', name: 'db' },
  { id: 'a-3', name: 'db' },
];

describe('refLinks', () => {
  it.each([
    ['a target: policy names link to the policies page', 'target', ['daily', 'weekly'], [
      { label: 'daily', href: '/policies' },
      { label: 'weekly', href: '/policies' },
    ]],
    ['a policy: jobs link to their job page, the default stays text', 'policy', ['default', 'web-1/app'], [
      { label: 'default' },
      { label: 'web-1/app', href: '/jobs/a-1/app' },
    ]],
    ['a credential: a job of an unknown or ambiguous host stays text', 'credential', ['db/pg', 'gone/x'], [
      { label: 'db/pg' },
      { label: 'gone/x' },
    ]],
    ['a job name with a slash keeps it', 'credential', ['web-1/a/b'], [{ label: 'web-1/a/b', href: '/jobs/a-1/a%2Fb' }]],
  ] as const)('%s', (_name, kind, refs, want) => {
    expect(refLinks(kind, [...refs], agents)).toEqual(want);
  });

  it('leaves job refs as text without the agent list', () => {
    expect(refLinks('policy', ['web-1/app'])).toEqual([{ label: 'web-1/app' }]);
  });

  it('leaves the refs of an unknown kind as text', () => {
    expect(refLinks(undefined, ['x'])).toEqual([{ label: 'x' }]);
  });
});
