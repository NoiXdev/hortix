import { useCallback, useEffect } from 'react';
import { queryOptions, useQuery, useQueryClient } from '@tanstack/react-query';
import { useRouter } from '@tanstack/react-router';
import { api, onUnauthorized, unwrap } from '../api/client.ts';
import type { components } from '../api/schema';

export type Session = components['schemas']['SessionView'];
export type Role = Session['role'];

/** GET /session: the signed-in user. Fetched by the route guard and kept
 *  until the session changes (login, logout, a 401). */
export const sessionQuery = queryOptions({
  queryKey: ['session'],
  queryFn: () => unwrap(api.GET('/api/v1/session')),
  staleTime: Infinity,
  retry: false,
});

/** GET /setup/status: whether the first admin must still be created. */
export const setupStatusQuery = queryOptions({
  queryKey: ['setup-status'],
  queryFn: () => unwrap(api.GET('/api/v1/setup/status')),
  staleTime: Infinity,
});

export interface SessionInfo {
  user: string;
  role: Role;
  isAdmin: boolean;
  /** The hub's config file, "" without one (GET /session). */
  configPath: string;
}

/**
 * useSession returns the signed-in user. Pages under the shell always have
 * one (the route guard loaded it); anything else reads as a viewer, so a
 * missing session never shows an admin control.
 */
export function useSession(): SessionInfo {
  const { data } = useQuery(sessionQuery);
  const role: Role = data?.role ?? 'viewer';
  return { user: data?.username ?? '', role, isAdmin: role === 'admin', configPath: data?.config_path ?? '' };
}

/** The pages that need no session; a 401 there is not an ended session. */
const PUBLIC_PATHS = new Set(['/login', '/setup']);

/**
 * safeNext returns the `next` search parameter when it is a path on this
 * site (and not the login page itself), else '/'. It keeps a crafted link
 * from sending a user elsewhere after signing in.
 */
export function safeNext(next: unknown): string {
  if (typeof next !== 'string' || !next.startsWith('/') || next.startsWith('//') || next.startsWith('/\\')) return '/';
  const path = next.split(/[?#]/)[0];
  return PUBLIC_PATHS.has(path) ? '/' : next;
}

/**
 * useSessionExpiryRedirect turns the 401s of an ended session (expired,
 * logged out in another tab, user disabled) into one navigation to
 * /login?next=<the page>. Mounted once, by the root route.
 *
 * A 401 is ignored while the router is on a public page or history is
 * already going to one: when nothing blocks it, router.navigate commits the
 * new location to history synchronously, so requests that fail together
 * start one navigation. A navigation that a held page refuses (a dialog
 * showing a one-time secret, lib/holdPage.ts) never settles and leaves
 * history where it was, so the next 401 after the hold ends redirects
 * again. The cached data of the old session is dropped only once the
 * router has landed on /login.
 */
export function useSessionExpiryRedirect(): void {
  const router = useRouter();
  const queryClient = useQueryClient();
  useEffect(() => {
    let clearOnLogin = false;
    const stopResolved = router.subscribe('onResolved', ({ toLocation }) => {
      if (!clearOnLogin || toLocation.pathname !== '/login') return;
      clearOnLogin = false;
      queryClient.clear();
    });
    const stopUnauthorized = onUnauthorized(() => {
      const { pathname, href } = router.state.location;
      if (PUBLIC_PATHS.has(pathname) || PUBLIC_PATHS.has(router.history.location.pathname)) return;
      clearOnLogin = true;
      void router.navigate({ to: '/login', search: { next: href } });
    });
    return () => {
      stopResolved();
      stopUnauthorized();
    };
  }, [router, queryClient]);
}

/** useLogout ends the session, goes to the login page and then drops the
 *  cache (after, so the page being left does not refetch into it). */
export function useLogout(): () => Promise<void> {
  const router = useRouter();
  const queryClient = useQueryClient();
  return useCallback(async () => {
    try {
      await api.DELETE('/api/v1/session');
    } catch {
      // The session is gone either way; go to the login page.
    }
    await router.navigate({ to: '/login', search: {} });
    queryClient.clear();
  }, [router, queryClient]);
}
