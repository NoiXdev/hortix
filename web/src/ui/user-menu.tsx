import { useEffect, useId, useRef, useState } from 'react';
import { ChevronUp, LogOut, UserRound } from 'lucide-react';
import { useT } from '../i18n/useT.ts';
import { useLogout, useSession } from '../lib/session.ts';

/** UserMenu shows the signed-in user and role, and logs out. Escape or a
 *  click outside closes it. */
export function UserMenu() {
  const t = useT();
  const { user, role } = useSession();
  const logout = useLogout();
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const menuId = useId();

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
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={menuId}
        title={t('shell.userMenu')}
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-sm hover:bg-ink"
      >
        <UserRound className="h-4 w-4 text-muted" aria-hidden="true" />
        <span className="truncate">{user}</span>
        <ChevronUp className={`ml-auto h-4 w-4 text-muted transition-transform ${open ? '' : 'rotate-180'}`} aria-hidden="true" />
      </button>
      {open && (
        <div id={menuId} role="menu" aria-label={t('shell.userMenu')} className="absolute bottom-full left-0 mb-1 w-full rounded-md border border-border bg-surface p-1 shadow-lg">
          <div className="px-2 py-1.5 text-xs text-muted">
            <div className="font-mono text-text">{user}</div>
            <div>{t(`shell.roles.${role}`)}</div>
          </div>
          <button
            type="button"
            role="menuitem"
            onClick={() => void logout()}
            className="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-sm hover:bg-ink"
          >
            <LogOut className="h-4 w-4" aria-hidden="true" />
            {t('shell.logout')}
          </button>
        </div>
      )}
    </div>
  );
}
