import { Link, Outlet } from '@tanstack/react-router';
import { useQuery } from '@tanstack/react-query';
import { Bell, HardDrive, KeyRound, LayoutDashboard, Lock, ScrollText, Server, ShieldCheck, UserRound, Users, type LucideIcon } from 'lucide-react';
import { useT } from '../i18n/useT.ts';
import type { MessageKey } from '../i18n/types.ts';
import { useSession } from '../lib/session.ts';
import { statusQuery } from '../lib/status.ts';
import { LanguageSelect } from './language-select.tsx';
import { Mark } from './mark.tsx';
import { UserMenu } from './user-menu.tsx';

type NavPath = '/' | '/agents' | '/targets' | '/policies' | '/credentials' | '/notifications' | '/users' | '/audit' | '/encryption' | '/account';

interface NavItem {
  to: NavPath;
  label: MessageKey;
  icon: LucideIcon;
}

// The navigation, in its groups: everyone's pages, the admin-only pages
// (hidden for a viewer, and guarded by the router), and the account.
const NAV: Array<{ adminOnly: boolean; items: NavItem[] }> = [
  {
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
    adminOnly: true,
    items: [
      { to: '/users', label: 'shell.nav.users', icon: Users },
      { to: '/audit', label: 'shell.nav.audit', icon: ScrollText },
      { to: '/encryption', label: 'shell.nav.encryption', icon: Lock },
    ],
  },
  { adminOnly: false, items: [{ to: '/account', label: 'shell.nav.account', icon: UserRound }] },
];

/**
 * Shell is the frame of every signed-in page: the navigation (admin-only
 * entries only for admins), the user menu with logout, the language switch
 * and the hub version, around the page (<Outlet />).
 */
export function Shell() {
  const t = useT();
  const { isAdmin } = useSession();
  const status = useQuery(statusQuery);
  return (
    <div className="flex min-h-screen">
      <aside className="sticky top-0 flex h-screen w-60 shrink-0 flex-col border-r border-border bg-card">
        <div className="flex items-center gap-2.5 px-5 py-5">
          <Mark size={28} />
          <span className="text-lg font-semibold tracking-tight">{t('common.product')}</span>
        </div>
        <nav aria-label={t('shell.nav.label')} className="flex flex-col gap-4 px-3">
          {NAV.filter((group) => isAdmin || !group.adminOnly).map((group) => (
            <ul key={group.items[0].to} className="flex flex-col gap-0.5">
              {group.items.map((item) => (
                <li key={item.to}>
                  <NavLink item={item} label={t(item.label)} />
                </li>
              ))}
            </ul>
          ))}
        </nav>
        <div className="mt-auto flex flex-col gap-3 border-t border-border px-3 py-4">
          <UserMenu />
          <div className="flex items-center justify-between px-2">
            <LanguageSelect />
            {status.data && <span className="font-mono text-xs text-muted-foreground">{t('shell.version', { version: status.data.version })}</span>}
          </div>
        </div>
      </aside>
      <main className="min-w-0 flex-1 px-8 py-8">
        <div className="mx-auto max-w-6xl">
          <Outlet />
        </div>
      </main>
    </div>
  );
}

function NavLink({ item, label }: { item: NavItem; label: string }) {
  const Icon = item.icon;
  return (
    <Link
      to={item.to}
      activeOptions={{ exact: item.to === '/' }}
      className="flex items-center gap-2.5 rounded-md border-l-2 border-transparent px-3 py-2 text-sm text-muted-foreground hover:bg-background hover:text-foreground"
      activeProps={{ className: 'border-primary! bg-background text-foreground!', 'aria-current': 'page' }}
    >
      <Icon className="h-4 w-4" aria-hidden="true" />
      {label}
    </Link>
  );
}
