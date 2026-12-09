import { afterEach, describe, expect, it, vi } from 'vitest';
import { createApi, unwrap } from './client.ts';
import { ApiError } from './problem.ts';
import { json, mockApi, problem } from '../test/api.ts';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('the API client', () => {
  it('returns the data of a success', async () => {
    mockApi({ 'GET /api/v1/status': () => json({ version: '1.0.0', agents_online: 0, agents_total: 0 }) });
    const api = createApi({ onUnauthorized: () => {} });
    const status = await unwrap(api.GET('/api/v1/status'));
    expect(status.version).toBe('1.0.0');
  });

  it('throws an ApiError for a problem', async () => {
    mockApi({ 'GET /api/v1/status': () => problem(503, 'starting') });
    const api = createApi({ onUnauthorized: () => {} });
    await expect(api.GET('/api/v1/status')).rejects.toMatchObject({ status: 503, detail: 'starting' });
    await expect(api.GET('/api/v1/status')).rejects.toBeInstanceOf(ApiError);
  });

  it.each([
    ['GET', '/api/v1/agents', true],
    ['DELETE', '/api/v1/session', false],
    ['GET', '/api/v1/session', false],
    ['POST', '/api/v1/session', false],
    ['POST', '/api/v1/session/totp', false],
    ['POST', '/api/v1/setup', false],
  ] as const)('reports a 401 on %s %s as an ended session: %s', async (method, path, reported) => {
    mockApi({ [`${method} ${path}`]: () => problem(401, 'unauthorized') });
    const onUnauthorized = vi.fn();
    const api = createApi({ onUnauthorized });
    const call = api.request(method.toLowerCase() as 'get', path as '/api/v1/agents');
    await expect(call).rejects.toMatchObject({ status: 401 });
    expect(onUnauthorized).toHaveBeenCalledTimes(reported ? 1 : 0);
  });
});
