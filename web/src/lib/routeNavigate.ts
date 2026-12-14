import { useCallback, type MouseEvent } from 'react';
import { useNavigate } from '@tanstack/react-router';

/** The `onNavigate(to, event)` Brix's links (NavItem, UserMenu link rows,
 *  PageHeader's back link) call for a press the app routes itself. */
export type RouteNavigate = (to: string, event: MouseEvent<HTMLAnchorElement>) => void;

/**
 * useRouteNavigate binds Brix's `onNavigate` to the router: it cancels the
 * anchor's default (no full page load) and navigates in the SPA. Brix only
 * calls it for a plain primary press, so a modified press (new tab) stays
 * the browser's.
 */
export function useRouteNavigate(): RouteNavigate {
  const navigate = useNavigate();
  return useCallback(
    (to, event) => {
      event.preventDefault();
      void navigate({ href: to });
    },
    [navigate],
  );
}
