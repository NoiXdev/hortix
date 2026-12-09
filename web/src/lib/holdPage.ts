import { useBlocker } from '@tanstack/react-router';

/**
 * useHoldPage keeps the page while `active`: every route change (a link,
 * browser back, a redirect) is refused, and leaving or reloading the tab
 * asks first (beforeunload). A dialog that is fetching or showing a
 * one-time secret holds the page with it, so nothing but its own close
 * button discards the value. The session-expiry redirect is refused too
 * (and the cache is kept); since a refused navigation leaves history where
 * it was, the next 401 after the hold ends sends the user to login
 * (lib/session.ts useSessionExpiryRedirect).
 */
export function useHoldPage(active: boolean): void {
  useBlocker({ shouldBlockFn: () => true, enableBeforeUnload: () => active, disabled: !active });
}
