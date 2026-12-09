import { Outlet } from '@tanstack/react-router';
import { useSessionExpiryRedirect } from '../lib/session.ts';

/** RootLayout is the root route's component: every page, plus the one
 *  listener that sends an ended session to the login page. */
export function RootLayout() {
  useSessionExpiryRedirect();
  return <Outlet />;
}
