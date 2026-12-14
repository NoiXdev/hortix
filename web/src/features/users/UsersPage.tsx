import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Badge, Button, Card, PageHeader, RelativeTime, Table, TableBody, TableCaption, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { usersQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { ManagedBadge } from '../../ui/managed-badge.tsx';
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
            <Button variant="default" onClick={() => setCreating(true)}>
              {t('users.new')}
            </Button>
          </>
        }
      />
      <div className="flex flex-col gap-4">
        <ErrorBanner error={users.error} />
        <Card className="py-1">
          <Table loading={users.isPending}>
            <TableCaption className="sr-only">{t('shell.nav.users')}</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead>{t('users.columns.username')}</TableHead>
                <TableHead>{t('users.columns.role')}</TableHead>
                <TableHead>{t('users.columns.status')}</TableHead>
                <TableHead>{t('users.columns.totp')}</TableHead>
                <TableHead>{t('users.columns.created')}</TableHead>
                <TableHead>
                  <span className="sr-only">{t('common.actions')}</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {users.isPending && <TableEmpty colspan={COLUMNS} loading loadingText={t('common.loading')} />}
              {users.data && rows.length === 0 && <TableEmpty colspan={COLUMNS}>{t('users.empty')}</TableEmpty>}
              {rows.map((u) => (
                <TableRow key={u.id}>
                  <TableCell>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-mono font-medium">{u.username}</span>
                      {u.username === me && <Badge>{t('users.you')}</Badge>}
                      {u.managed && <ManagedBadge />}
                    </div>
                  </TableCell>
                  <TableCell>{t(`shell.roles.${u.role}`)}</TableCell>
                  <TableCell className={u.disabled ? 'text-muted-foreground' : undefined}>{u.disabled ? t('users.status.disabled') : t('users.status.active')}</TableCell>
                  <TableCell className={u.totp_enabled ? undefined : 'text-muted-foreground'}>{u.totp_enabled ? t('users.totp.on') : t('users.totp.off')}</TableCell>
                  <TableCell>
                    <RelativeTime datetime={u.created_at} focusable={false} className="font-mono text-sm" />
                  </TableCell>
                  <TableCell>
                    <UserActions user={u} self={u.username === me} />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Card>
      </div>
      {creating && <UserFormDialog onClose={() => setCreating(false)} />}
    </>
  );
}
