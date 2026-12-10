import { useEffect, useId, useRef, useState } from 'react';
import { ChevronUp, LogOut, UserRound } from 'lucide-react';
import { ReloadButton } from '../features/system/ReloadButton.tsx';
import { useT } from '../i18n/useT.ts';
import { useLogout, useSession } from '../lib/session.ts';

// A plain button in the menu's list.
const ITEM = 'flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-sm hover:bg-background disabled:opacity-50';

/**
 * UserMenu is a disclosure: a button (aria-expanded) that shows the
 * signed-in user, the role and the actions as a plain list of buttons
 * (config reload for admins, logout). Escape or a click outside closes it.
 */
export function UserMenu() {
  const t = useT();
  const { user, role, isAdmin } = useSession();
  const logout = useLogout();
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const panelId = useId();

  useEffect(() => {
    if (!open) return;
    const onPointer = (e: MouseEvent) => {
      if (!root.current?.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    document.addEventListener('mousedown', onPointer);
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('mousedown', onPointer);
      document.removeEventListener('keydown', onKey);
    };
  }, [open]);

  return (
    <div ref={root} className="relative">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={panelId}
        title={t('shell.userMenu')}
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-sm hover:bg-background"
      >
        <UserRound className="h-4 w-4 text-muted-foreground" aria-hidden="true" />
        <span className="truncate">{user}</span>
        <ChevronUp className={`ml-auto h-4 w-4 text-muted-foreground transition-transform ${open ? 'rotate-180' : ''}`} aria-hidden="true" />
      </button>
      <div id={panelId} hidden={!open} className="absolute bottom-full left-0 mb-1 w-full rounded-md border border-border bg-card p-1 shadow-lg">
        <div className="px-2 py-1.5 text-xs text-muted-foreground">
          <div className="font-mono text-foreground">{user}</div>
          <div>{t(`shell.roles.${role}`)}</div>
        </div>
        <ul>
          {isAdmin && (
            <li>
              <ReloadButton className={ITEM} />
            </li>
          )}
          <li>
            <button type="button" onClick={() => void logout()} className={ITEM}>
              <LogOut className="h-4 w-4" aria-hidden="true" />
              {t('shell.logout')}
            </button>
          </li>
        </ul>
      </div>
    </div>
  );
}
