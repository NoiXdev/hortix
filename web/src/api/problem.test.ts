import { describe, expect, it } from 'vitest';
import { ApiError, apiErrorFrom, problemMessage, isApiError } from './problem.ts';

describe('apiErrorFrom', () => {
  it('reads the problem document, refs and Retry-After', async () => {
    const res = new Response(JSON.stringify({ status: 409, title: 'Conflict', detail: 'in use', refs: ['policy:daily'] }), {
      status: 409,
      headers: { 'Content-Type': 'application/problem+json', 'Retry-After': '30' },
    });
    const err = await apiErrorFrom(res);
    expect(err).toBeInstanceOf(ApiError);
    expect(err.status).toBe(409);
    expect(err.detail).toBe('in use');
    expect(err.refs).toEqual(['policy:daily']);
    expect(err.retryAfter).toBe(30);
    expect(err.message).toBe('in use');
  });

  it('survives a body that is not JSON', async () => {
    const err = await apiErrorFrom(new Response('gateway timeout', { status: 504 }));
    expect(err.status).toBe(504);
    expect(err.detail).toBeUndefined();
    expect(err.refs).toEqual([]);
  });

  it('joins the field errors into the message', async () => {
    const body = { status: 422, title: 'Unprocessable Entity', detail: 'validation failed', errors: [{ message: 'expected length >= 1', location: 'body.name' }] };
    const err = await apiErrorFrom(new Response(JSON.stringify(body), { status: 422 }));
    expect(err.errors).toEqual(['body.name: expected length >= 1']);
  });
});

describe('problemMessage', () => {
  it('prefers the detail, then the title, then the fallback', () => {
    expect(problemMessage(new ApiError(409, { detail: 'agent offline' }), 'x')).toBe('agent offline');
    expect(problemMessage(new ApiError(500, { title: 'Internal Server Error' }), 'x')).toBe('Internal Server Error');
    expect(problemMessage(new ApiError(502, undefined), 'fallback')).toBe('fallback');
    expect(problemMessage(new TypeError('Failed to fetch'), 'fallback')).toBe('fallback');
  });
});

describe('isApiError', () => {
  it('matches the status when given', () => {
    const err = new ApiError(409, { detail: 'x' });
    expect(isApiError(err)).toBe(true);
    expect(isApiError(err, 409)).toBe(true);
    expect(isApiError(err, 404)).toBe(false);
    expect(isApiError(new Error('x'))).toBe(false);
  });
});
