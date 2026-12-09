import createClient, { type Client, type Middleware } from 'openapi-fetch';
import type { paths } from './schema';
import { apiErrorFrom } from './problem.ts';

/** The answers that are no ended session: a refused sign-in, and the
 * session probe of the route guard, which handles its own 401. */
const AUTH_REQUESTS = new Set(['GET /api/v1/session', 'POST /api/v1/session', 'POST /api/v1/session/totp', 'POST /api/v1/setup']);

export interface ApiOptions {
  /** Called for every 401 outside the sign-in requests: the session has
   * ended (expired, logged out in another tab, user disabled). */
  onUnauthorized: () => void;
}

export type Api = Client<paths>;

/**
 * createApi builds an openapi-fetch client typed by schema.d.ts. Every
 * non-2xx response is thrown as an ApiError (problem.ts), so TanStack Query
 * sees it as `error`; a 401 is also reported to `onUnauthorized`. Requests
 * are same-origin and carry the session cookie.
 *
 * fetch is looked up per request, not bound at creation, so tests can stub
 * the global fetch after this module has loaded.
 */
export function createApi({ onUnauthorized }: ApiOptions): Api {
  const client = createClient<paths>({
    baseUrl: '',
    credentials: 'same-origin',
    fetch: (req) => globalThis.fetch(req),
  });
  const throwOnError: Middleware = {
    async onResponse({ request, response }) {
      if (response.ok) return response;
      if (response.status === 401 && !AUTH_REQUESTS.has(`${request.method} ${new URL(request.url).pathname}`)) {
        onUnauthorized();
      }
      throw await apiErrorFrom(response);
    },
  };
  client.use(throwOnError);
  return client;
}

const unauthorizedListeners = new Set<() => void>();

/**
 * onUnauthorized subscribes to the ended-session 401s of `api`; the app
 * root (lib/session.ts) turns them into one redirect to the login page.
 * Returns the unsubscribe function.
 */
export function onUnauthorized(listener: () => void): () => void {
  unauthorizedListeners.add(listener);
  return () => {
    unauthorizedListeners.delete(listener);
  };
}

/** api is the one client every page uses:
 *  `unwrap(api.GET('/api/v1/agents/{id}', { params: { path: { id } } }))`. */
export const api = createApi({
  onUnauthorized: () => {
    for (const listener of [...unauthorizedListeners]) listener();
  },
});

/**
 * unwrap returns the typed body of a request made with `api`. A failure
 * has already been thrown as an ApiError by the middleware, so reaching
 * here means success; a 204 resolves to undefined.
 */
export async function unwrap<T>(request: Promise<{ data?: T }>): Promise<T> {
  const { data } = await request;
  return data as T;
}
