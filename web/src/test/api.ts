import { vi } from 'vitest';

/** A handler answers one mocked API route. */
export type MockHandler = (req: Request) => Response | Promise<Response>;

/**
 * mockApi replaces the global fetch with a router keyed by "METHOD /path"
 * (no query string), e.g. `'GET /api/v1/session'`. An unknown route answers
 * 404, so a test fails visibly instead of hanging. Returns the mock, whose
 * calls hold the Requests sent (read a body with `await req.clone().json()`).
 */
export function mockApi(routes: Record<string, MockHandler>) {
  const fn = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), window.location.href), init);
    const key = `${req.method} ${new URL(req.url).pathname}`;
    const handler = routes[key];
    if (!handler) return problem(404, `no mock for ${key}`);
    return handler(req);
  });
  vi.stubGlobal('fetch', fn);
  return fn;
}

/** problem builds a problem+json response, as the hub sends it. */
export function problem(status: number, detail: string, extra: Record<string, unknown> = {}, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify({ status, title: 'Error', detail, ...extra }), {
    status,
    headers: { 'Content-Type': 'application/problem+json', ...headers },
  });
}

/** json answers a route with a JSON body. */
export function json(body: unknown, status = 200): Response {
  return Response.json(body, { status });
}

/** requestsTo lists the requests a mock received for "METHOD /path". */
export function requestsTo(fn: ReturnType<typeof mockApi>, key: string): Request[] {
  return fn.mock.calls
    .map(([input]) => input)
    .filter((input): input is Request => input instanceof Request)
    .filter((req) => `${req.method} ${new URL(req.url).pathname}` === key);
}

/** The routes every signed-in page needs: setup done, a session (with the
 *  hub's config file path when given) and the status. */
export function signedIn(
  role: 'admin' | 'viewer',
  username = role === 'admin' ? 'alice' : 'victor',
  configPath?: string,
): Record<string, MockHandler> {
  return {
    'GET /api/v1/setup/status': () => json({ needed: false }),
    'GET /api/v1/session': () => json({ username, role, ...(configPath ? { config_path: configPath } : {}) }),
    'GET /api/v1/status': () => json({ version: '1.2.3', agents_online: 1, agents_total: 2 }),
  };
}
