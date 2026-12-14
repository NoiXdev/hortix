import { Outlet, useLocation } from '@tanstack/react-router';
import { useQuery } from '@tanstack/react-query';
import { NavItem, NavSection, NavSidebar } from '@noix-dev/brix-react';
import { Bell, HardDrive, KeyRound, LayoutDashboard, Lock, ScrollText, Server, ShieldCheck, UserRound, Users, type LucideIcon } from 'lucide-react';
import { useT } from '../i18n/useT.ts';
import type { MessageKey } from '../i18n/types.ts';
import { useRouteNavigate } from '../lib/routeNavigate.ts';
import { useSession } from '../lib/session.ts';
import { statusQuery } from '../lib/status.ts';
import { LanguageSelect } from './language-select.tsx';
import { Mark } from './mark.tsx';
import { UserMenu } from './user-menu.tsx';

type NavPath = '/' | '/agents' | '/targets' | '/policies' | '/credentials' | '/notifications' | '/users' | '/audit' | '/encryption' | '/account';

interface NavEntry {
  to: NavPath;
  label: MessageKey;
  icon: LucideIcon;
}

// The navigation, in its groups, each a Brix NavSection under its heading:
// everyone's pages, the admin-only pages (hidden for a viewer, and guarded
// by the router), and the account.
const NAV: Array<{ title: MessageKey; adminOnly: boolean; items: NavEntry[] }> = [
  {
    title: 'shell.nav.groups.backups',
    adminOnly: false,
    items: [
      { to: '/', label: 'shell.nav.overview', icon: LayoutDashboard },
      { to: '/agents', label: 'shell.nav.agents', icon: Server },
      { to: '/targets', label: 'shell.nav.targets', icon: HardDrive },
      { to: '/policies', label: 'shell.nav.policies', icon: ShieldCheck },
      { to: '/credentials', label: 'shell.nav.credentials', icon: KeyRound },
      { to: '/notifications', label: 'shell.nav.notifications', icon: Bell },
    ],
  },
  {
    title: 'shell.nav.groups.admin',
    adminOnly: true,
    items: [
      { to: '/users', label: 'shell.nav.users', icon: Users },
      { to: '/audit', label: 'shell.nav.audit', icon: ScrollText },
      { to: '/encryption', label: 'shell.nav.encryption', icon: Lock },
    ],
  },
  { title: 'shell.nav.groups.personal', adminOnly: false, items: [{ to: '/account', label: 'shell.nav.account', icon: UserRound }] },
];

/** isCurrent says whether the page at `pathname` belongs to the entry `to`:
 *  the overview only at '/', any other entry at its path and below it
 *  (an agent's page is under Agents). */
function isCurrent(to: NavPath, pathname: string): boolean {
  if (to === '/') return pathname === '/';
  return pathname === to || pathname.startsWith(`${to}/`);
}

/**
 * Shell is the frame of every signed-in page: Brix's navigation column (the
 * mark and the product on top, admin-only entries only for admins, the
 * current page marked), its footer with the user menu, the language switch
 * and the hub version, beside the page (<Outlet />). Rows route in the SPA
 * through onNavigate.
 */
export function Shell() {
  const t = useT();
  const { isAdmin } = useSession();
  const status = useQuery(statusQuery);
  const pathname = useLocation({ select: (l) => l.pathname });
  const onNavigate = useRouteNavigate();
  return (
    <div className="flex min-h-screen">
      <NavSidebar
        aria-label={t('shell.nav.label')}
        onNavigate={onNavigate}
        className="sticky top-0 h-screen"
        top={() => (
          <div className="flex items-center gap-2.5 px-2 pt-2 pb-4">
            <Mark size={28} />
            <span className="text-lg font-semibold tracking-tight">{t('common.product')}</span>
          </div>
        )}
        footer={
          <div className="flex flex-col gap-2 border-t border-sidebar-border pt-3">
            <UserMenu />
            <div className="flex items-center justify-between gap-2 px-1">
              <LanguageSelect className="w-auto" />
              {status.data && <span className="font-mono text-xs text-muted-foreground">{t('shell.version', { version: status.data.version })}</span>}
            </div>
          </div>
        }
      >
        {NAV.filter((group) => isAdmin || !group.adminOnly).map((group) => (
          <NavSection key={group.title} title={t(group.title)}>
            {group.items.map((item) => {
              const Icon = item.icon;
              return (
                <NavItem key={item.to} to={item.to} current={isCurrent(item.to, pathname)} icon={<Icon aria-hidden="true" />}>
                  {t(item.label)}
                </NavItem>
              );
            })}
          </NavSection>
        ))}
      </NavSidebar>
      <main className="min-w-0 flex-1 px-8 py-8">
        {/* Brix's PageHeader insets its head for heading a card; here it heads
            the page, so the head drops its inline padding and the title, the
            actions and the content below share one edge. */}
        <div className="mx-auto max-w-6xl [&_[data-slot=page-head]]:px-0">
          <Outlet />
        </div>
      </main>
    </div>
  );
}
