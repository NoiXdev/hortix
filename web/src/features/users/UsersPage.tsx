import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { PageHeader } from '@noix-dev/brix-react';
import { usersQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import { Age } from '../../ui/age.tsx';
import { Badge } from '../../ui/badge.tsx';
import { Button } from '../../ui/button.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { ManagedBadge } from '../../ui/managed-badge.tsx';
import { EmptyRow, Table, Td, Th } from '../../ui/table.tsx';
import { UserActions } from './UserActions.tsx';
import { UserFormDialog } from './UserForm.tsx';

const COLUMNS = 6;

/** UsersPage lists the hub's users for admins (the route is admin-only):
 *  create, edit, disable, delete and reset two-factor. Config-managed users
 *  are read-only, apart from the two-factor reset. */
export function UsersPage() {
  const t = useT();
  const { user: me } = useSession();
  const users = useQuery(usersQuery);
  const [creating, setCreating] = useState(false);
  const rows = users.data ?? [];

  return (
    <>
      <PageHeader
        title={t('shell.nav.users')}
        actions={
          <>
            <Button variant="primary" onClick={() => setCreating(true)}>
              {t('users.new')}
            </Button>
          </>
        }
      />
      <div className="flex flex-col gap-4">
        <ErrorBanner error={users.error} />
        <Table label={t('shell.nav.users')}>
          <thead>
            <tr>
              <Th>{t('users.columns.username')}</Th>
              <Th>{t('users.columns.role')}</Th>
              <Th>{t('users.columns.status')}</Th>
              <Th>{t('users.columns.totp')}</Th>
              <Th>{t('users.columns.created')}</Th>
              <Th>
                <span className="sr-only">{t('common.actions')}</span>
              </Th>
            </tr>
          </thead>
          <tbody>
            {users.isPending && <EmptyRow colSpan={COLUMNS}>{t('common.loading')}</EmptyRow>}
            {users.data && rows.length === 0 && <EmptyRow colSpan={COLUMNS}>{t('users.empty')}</EmptyRow>}
            {rows.map((u) => (
              <tr key={u.id}>
                <Td>
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono font-medium">{u.username}</span>
                    {u.username === me && <Badge>{t('users.you')}</Badge>}
                    {u.managed && <ManagedBadge />}
                  </div>
                </Td>
                <Td>{t(`shell.roles.${u.role}`)}</Td>
                <Td className={u.disabled ? 'text-muted-foreground' : undefined}>{u.disabled ? t('users.status.disabled') : t('users.status.active')}</Td>
                <Td className={u.totp_enabled ? undefined : 'text-muted-foreground'}>{u.totp_enabled ? t('users.totp.on') : t('users.totp.off')}</Td>
                <Td>
                  <Age date={u.created_at} />
                </Td>
                <Td>
                  <UserActions user={u} self={u.username === me} />
                </Td>
              </tr>
            ))}
          </tbody>
        </Table>
      </div>
      {creating && <UserFormDialog onClose={() => setCreating(false)} />}
    </>
  );
}
