import { AppearancePicker, UserMenu as BrixUserMenu, type UserMenuItem } from '@noix-dev/brix-react';
import { useConfigReload } from '../features/system/configReload.tsx';
import { useT } from '../i18n/useT.ts';
import { APPEARANCE_PREFIX, THEMES } from '../lib/appearance.ts';
import { useRouteNavigate } from '../lib/routeNavigate.ts';
import { useLogout, useSession } from '../lib/session.ts';

const THEME_LIST = [...THEMES];

/**
 * UserMenu is the signed-in user's corner of the navigation footer: Brix's
 * UserMenu (the user and the role; the account page, the config reload for
 * admins, and logout set apart) and, below it, the light/dark switch
 * (Brix's AppearancePicker, mode only, remembered under `hortix.mode`).
 */
export function UserMenu() {
  const t = useT();
  const { user, role, isAdmin } = useSession();
  const logout = useLogout();
  const configReload = useConfigReload();
  const onNavigate = useRouteNavigate();

  const items: UserMenuItem[] = [
    { kind: 'link', id: 'account', label: t('shell.nav.account'), to: '/account' },
    ...(isAdmin ? [{ id: 'reload', label: t('system.reload.button'), disabled: configReload.pending }] : []),
  ];

  return (
    <div className="flex flex-col gap-2">
      <BrixUserMenu
        trigger="row"
        name={user}
        secondary={t(`shell.roles.${role}`)}
        items={items}
        leave={{ id: 'logout', label: t('shell.logout') }}
        onNavigate={onNavigate}
        onSelect={(id) => {
          if (id === 'reload') configReload.reload();
          else if (id === 'logout') void logout();
        }}
      />
      <AppearancePicker layout="popover" portal groups={['mode']} themes={THEME_LIST} storagePrefix={APPEARANCE_PREFIX} />
      {configReload.dialog}
    </div>
  );
}
