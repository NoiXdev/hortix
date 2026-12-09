import { describe, expect, it } from 'vitest';
import { ApiError } from './problem.ts';
import { fieldIssues } from './fieldErrors.ts';

describe('fieldIssues', () => {
  const cases: Array<{ name: string; err: unknown; fields: Record<string, string>; rest: string[] }> = [
    {
      name: 'catalog detail with several fields',
      err: new ApiError(422, { detail: 'name: required; schedule: invalid cron schedule: bad; targets[0]: unknown target "x"' }),
      fields: { name: 'required', schedule: 'invalid cron schedule: bad', targets: 'unknown target "x"' },
      rest: [],
    },
    {
      name: 'request validation locations',
      err: new ApiError(422, { detail: 'validation failed', errors: [{ location: 'body.s3.bucket', message: 'expected string' }] }),
      fields: { 's3.bucket': 'expected string' },
      rest: [],
    },
    { name: 'a line without a field', err: new ApiError(422, { detail: 'something odd' }), fields: {}, rest: ['something odd'] },
    { name: 'not a 422', err: new ApiError(409, { detail: 'name: taken' }), fields: {}, rest: [] },
    { name: 'a network failure', err: new TypeError('fetch failed'), fields: {}, rest: [] },
  ];
  it.each(cases)('$name', ({ err, fields, rest }) => {
    expect(fieldIssues(err)).toEqual({ fields, rest });
  });
});
