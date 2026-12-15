import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Button, Card, PageHeader, Table, TableBody, TableCaption, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { agentsQuery, credentialsQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { ManagedBadge } from '../../ui/managed-badge.tsx';
import { CredentialActions } from './CredentialActions.tsx';
import { CredentialFormDialog } from './CredentialForm.tsx';
import { CredentialUses } from './CredentialUses.tsx';

/** CredentialsPage lists the database credentials (never their passwords)
 *  and the jobs that use them. Admins create, edit and delete; config-managed
 *  ones are read-only. Admins also allow a credential per job, managed or
 *  not: the hub sends it only to allowed jobs. */
export function CredentialsPage() {
  const t = useT();
  const { isAdmin } = useSession();
  const credentials = useQuery(credentialsQuery);
  // Resolves the job refs of a refused delete into links; a failure leaves text.
  const agents = useQuery(agentsQuery).data ?? [];
  const [creating, setCreating] = useState(false);
  const rows = credentials.data ?? [];
  const columns = isAdmin ? 5 : 4;

  return (
    <>
      <PageHeader
        title={t('shell.nav.credentials')}
        actions={isAdmin && (
          <Button variant="default" onClick={() => setCreating(true)}>
            {t('credentials.new')}
          </Button>
        )}
      />
      <div className="flex flex-col gap-4">
        <ErrorBanner error={credentials.error} />
        <Card className="py-1">
          <Table loading={credentials.isPending}>
            <TableCaption className="sr-only">{t('shell.nav.credentials')}</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead>{t('credentials.columns.id')}</TableHead>
                <TableHead>{t('credentials.columns.user')}</TableHead>
                <TableHead>{t('credentials.columns.password')}</TableHead>
                <TableHead>{t('credentials.columns.jobs')}</TableHead>
                {isAdmin && (
                  <TableHead>
                    <span className="sr-only">{t('common.actions')}</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {credentials.isPending && <TableEmpty colspan={columns} loading loadingText={t('common.loading')} />}
              {credentials.data && rows.length === 0 && <TableEmpty colspan={columns}>{t('credentials.empty')}</TableEmpty>}
              {rows.map((c) => (
                <TableRow key={c.id}>
                  <TableCell>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-mono font-medium">{c.id}</span>
                      {c.managed && !c.config_removed && <ManagedBadge />}
                      {c.config_removed && <ManagedBadge removed />}
                    </div>
                  </TableCell>
                  <TableCell>
                    <span className="font-mono">{c.user}</span>
                  </TableCell>
                  <TableCell className={c.password_set ? undefined : 'text-muted-foreground'}>
                    {c.password_set ? t('credentials.passwordSet') : t('credentials.passwordMissing')}
                  </TableCell>
                  <TableCell>
                    <CredentialUses id={c.id} uses={c.uses ?? []} isAdmin={isAdmin} />
                  </TableCell>
                  {isAdmin && <TableCell>{!c.managed && <CredentialActions credential={c} agents={agents} />}</TableCell>}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Card>
      </div>
      {creating && <CredentialFormDialog onClose={() => setCreating(false)} />}
    </>
  );
}
