import { describe, expect, it } from 'vitest';
import { ApiError } from './problem.ts';
import { fieldIssues } from './fieldErrors.ts';

const KNOWN = ['name', 'schedule', 'targets', 's3.bucket'];

describe('fieldIssues', () => {
  const cases: Array<{ name: string; err: unknown; fields: Record<string, string>; rest: string[]; unplaced: boolean }> = [
    {
      name: 'catalog detail with several fields',
      err: new ApiError(422, { detail: 'name: required; schedule: invalid cron schedule: bad; targets[0]: unknown target "x"' }),
      fields: { name: 'required', schedule: 'invalid cron schedule: bad', targets: 'unknown target "x"' },
      rest: [],
      unplaced: false,
    },
    {
      name: 'request validation locations',
      err: new ApiError(422, { detail: 'validation failed', errors: [{ location: 'body.s3.bucket', message: 'expected string' }] }),
      fields: { 's3.bucket': 'expected string' },
      rest: [],
      unplaced: false,
    },
    { name: 'a line without a field', err: new ApiError(422, { detail: 'something odd' }), fields: {}, rest: ['something odd'], unplaced: true },
    { name: 'text that only looks like a field', err: new ApiError(422, { detail: 'invalid: x' }), fields: {}, rest: ['invalid: x'], unplaced: true },
    {
      name: 'mixed: a known field and an unrendered one',
      err: new ApiError(422, { detail: 'name: required; s3: required for type s3; type: unknown type "x"' }),
      fields: { name: 'required' },
      rest: ['s3: required for type s3', 'type: unknown type "x"'],
      unplaced: true,
    },
    { name: 'a 422 without lines', err: new ApiError(422, {}), fields: {}, rest: [], unplaced: true },
    { name: 'not a 422', err: new ApiError(409, { detail: 'name: taken' }), fields: {}, rest: [], unplaced: true },
    { name: 'a network failure', err: new TypeError('fetch failed'), fields: {}, rest: [], unplaced: true },
    { name: 'no error', err: null, fields: {}, rest: [], unplaced: false },
  ];
  it.each(cases)('$name', ({ err, fields, rest, unplaced }) => {
    expect(fieldIssues(err, KNOWN)).toEqual({ fields, rest, unplaced });
  });
});
