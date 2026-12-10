import { createRootRouteWithContext, createRoute, createRouter, redirect, type RouterHistory } from '@tanstack/react-router';
import type { QueryClient } from '@tanstack/react-query';
import { isApiError } from './api/problem.ts';
import { AccountPage } from './features/account/AccountPage.tsx';
import { AgentPage } from './features/agents/AgentPage.tsx';
import { AgentsPage } from './features/agents/AgentsPage.tsx';
import { AuditPage } from './features/audit/AuditPage.tsx';
import { CredentialsPage } from './features/credentials/CredentialsPage.tsx';
import { EncryptionPage } from './features/encryption/EncryptionPage.tsx';
import { JobPage } from './features/jobs/JobPage.tsx';
import { RunDetail } from './features/jobs/RunDetail.tsx';
import { LoginPage } from './features/auth/LoginPage.tsx';
import { SetupPage } from './features/auth/SetupPage.tsx';
import { NotificationsPage } from './features/notifications/NotificationsPage.tsx';
import { OverviewPage } from './features/overview/OverviewPage.tsx';
import { sessionQuery, setupStatusQuery } from './lib/session.ts';
import { RestorePage } from './features/restores/RestorePage.tsx';
import { RestoreWizard } from './features/restores/RestoreWizard.tsx';
import { PoliciesPage } from './features/policies/PoliciesPage.tsx';
import { TargetsPage } from './features/targets/TargetsPage.tsx';
import { UsersPage } from './features/users/UsersPage.tsx';
import { RootLayout } from './ui/root-layout.tsx';
import { NotFound, RouteError } from './ui/route-error.tsx';
import { Shell } from './ui/shell.tsx';

export interface RouterContext {
  queryClient: QueryClient;
}

/** The search of the restore wizard: the archive to restore from (by key,
 *  on `target` when given) and whether it is a pre-restore safety backup.
 *  Never a key. */
export interface RestoreSearch {
  archive?: string;
  target?: string;
  kind?: 'pre-restore';
}

/** The search of /login: where to go after signing in. */
export interface LoginSearch {
  next?: string;
}

const rootRoute = createRootRouteWithContext<RouterContext>()({
  component: RootLayout,
  errorComponent: RouteError,
  notFoundComponent: NotFound,
});

/** setupNeeded asks (once per page load, then from the cache) whether the
 *  first admin must still be created. */
async function setupNeeded(queryClient: QueryClient): Promise<boolean> {
  return (await queryClient.ensureQueryData(setupStatusQuery)).needed;
}

const setupRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/setup',
  beforeLoad: async ({ context }) => {
    if (!(await setupNeeded(context.queryClient))) throw redirect({ to: '/login', search: {}, replace: true });
  },
  component: SetupPage,
});

const loginRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/login',
  validateSearch: (search: Record<string, unknown>): LoginSearch => (typeof search.next === 'string' ? { next: search.next } : {}),
  beforeLoad: async ({ context }) => {
    if (await setupNeeded(context.queryClient)) throw redirect({ to: '/setup', replace: true });
  },
  component: LoginPage,
});

/**
 * appRoute is the guard and the shell of every signed-in page: setup
 * first, then a session (GET /session), else /login?next=<this page>. Its
 * children get the session in their route context.
 */
const appRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: 'app',
  beforeLoad: async ({ context, location }) => {
    if (await setupNeeded(context.queryClient)) throw redirect({ to: '/setup', replace: true });
    try {
      return { session: await context.queryClient.ensureQueryData(sessionQuery) };
    } catch (err) {
      if (isApiError(err, 401)) throw redirect({ to: '/login', search: { next: location.href }, replace: true });
      throw err;
    }
  },
  component: Shell,
  errorComponent: RouteError,
});

/** adminRoute holds the admin-only pages; a viewer is sent to the overview. */
const adminRoute = createRoute({
  getParentRoute: () => appRoute,
  id: 'admin',
  beforeLoad: ({ context }) => {
    if (context.session.role !== 'admin') throw redirect({ to: '/', replace: true });
  },
});

// One route per navigation entry, plus the sub-routes of a page (e.g.
// /agents/$id) under appRoute or, admin-only, adminRoute.
const overviewRoute = createRoute({ getParentRoute: () => appRoute, path: '/', component: OverviewPage });
const agentsRoute = createRoute({ getParentRoute: () => appRoute, path: '/agents', component: AgentsPage });
const agentRoute = createRoute({ getParentRoute: () => appRoute, path: '/agents/$id', component: AgentPage });
const jobRoute = createRoute({ getParentRoute: () => appRoute, path: '/jobs/$agent/$job', component: JobPage });
const runRoute = createRoute({ getParentRoute: () => appRoute, path: '/jobs/$agent/$job/runs/$id', component: RunDetail });
const restoreRoute = createRoute({ getParentRoute: () => appRoute, path: '/restores/$id', component: RestorePage });
const targetsRoute = createRoute({ getParentRoute: () => appRoute, path: '/targets', component: TargetsPage });
const policiesRoute = createRoute({ getParentRoute: () => appRoute, path: '/policies', component: PoliciesPage });
const credentialsRoute = createRoute({ getParentRoute: () => appRoute, path: '/credentials', component: CredentialsPage });
const notificationsRoute = createRoute({ getParentRoute: () => appRoute, path: '/notifications', component: NotificationsPage });
const accountRoute = createRoute({ getParentRoute: () => appRoute, path: '/account', component: AccountPage });
const usersRoute = createRoute({ getParentRoute: () => adminRoute, path: '/users', component: UsersPage });
const auditRoute = createRoute({ getParentRoute: () => adminRoute, path: '/audit', component: AuditPage });
const restoreWizardRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: '/jobs/$agent/$job/restore',
  validateSearch: (search: Record<string, unknown>): RestoreSearch => ({
    ...(typeof search.archive === 'string' ? { archive: search.archive } : {}),
    ...(typeof search.target === 'string' ? { target: search.target } : {}),
    ...(search.kind === 'pre-restore' ? { kind: 'pre-restore' as const } : {}),
  }),
  component: RestoreWizard,
});
const encryptionRoute = createRoute({ getParentRoute: () => adminRoute, path: '/encryption', component: EncryptionPage });

const routeTree = rootRoute.addChildren([
  setupRoute,
  loginRoute,
  appRoute.addChildren([
    overviewRoute,
    agentsRoute,
    agentRoute,
    jobRoute,
    runRoute,
    restoreRoute,
    targetsRoute,
    policiesRoute,
    credentialsRoute,
    notificationsRoute,
    accountRoute,
    adminRoute.addChildren([usersRoute, auditRoute, encryptionRoute, restoreWizardRoute]),
  ]),
]);

/** createAppRouter builds the router; tests pass a memory history. */
// Every route gets RouteError as its error boundary (defaultErrorComponent):
// a page that fails renders it inside the shell, with the root (and its
// session-expiry listener) still mounted. appRoute's own guard failing (hub
// unreachable) renders it in place of the shell.
export function createAppRouter({ queryClient, history }: { queryClient: QueryClient; history?: RouterHistory }) {
  return createRouter({ routeTree, context: { queryClient }, history, defaultErrorComponent: RouteError });
}

export type AppRouter = ReturnType<typeof createAppRouter>;

declare module '@tanstack/react-router' {
  interface Register {
    router: AppRouter;
  }
}
