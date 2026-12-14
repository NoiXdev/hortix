import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { PageHeader } from '@noix-dev/brix-react';
import { agentsQuery, credentialsQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import { Button } from '../../ui/button.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { ManagedBadge } from '../../ui/managed-badge.tsx';
import { RefList } from '../../ui/ref-list.tsx';
import { EmptyRow, Table, Td, Th } from '../../ui/table.tsx';
import { CredentialActions } from './CredentialActions.tsx';
import { CredentialFormDialog } from './CredentialForm.tsx';

/** CredentialsPage lists the database credentials (never their passwords).
 *  Admins create, edit and delete; config-managed ones are read-only. */
export function CredentialsPage() {
  const t = useT();
  const { isAdmin } = useSession();
  const credentials = useQuery(credentialsQuery);
  // Only resolves the job refs of used_by into links; a failure leaves text.
  const agents = useQuery(agentsQuery).data ?? [];
  const [creating, setCreating] = useState(false);
  const rows = credentials.data ?? [];
  const columns = isAdmin ? 5 : 4;

  return (
    <>
      <PageHeader
        title={t('shell.nav.credentials')}
        actions={isAdmin && (
          <Button variant="primary" onClick={() => setCreating(true)}>
            {t('credentials.new')}
          </Button>
        )}
      />
      <div className="flex flex-col gap-4">
        <ErrorBanner error={credentials.error} />
        <Table label={t('shell.nav.credentials')}>
          <thead>
            <tr>
              <Th>{t('credentials.columns.id')}</Th>
              <Th>{t('credentials.columns.user')}</Th>
              <Th>{t('credentials.columns.password')}</Th>
              <Th>{t('credentials.columns.usedBy')}</Th>
              {isAdmin && (
                <Th>
                  <span className="sr-only">{t('common.actions')}</span>
                </Th>
              )}
            </tr>
          </thead>
          <tbody>
            {credentials.isPending && <EmptyRow colSpan={columns}>{t('common.loading')}</EmptyRow>}
            {credentials.data && rows.length === 0 && <EmptyRow colSpan={columns}>{t('credentials.empty')}</EmptyRow>}
            {rows.map((c) => (
              <tr key={c.id}>
                <Td>
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono font-medium">{c.id}</span>
                    {c.managed && !c.config_removed && <ManagedBadge />}
                    {c.config_removed && <ManagedBadge removed />}
                  </div>
                </Td>
                <Td>
                  <span className="font-mono">{c.user}</span>
                </Td>
                <Td className={c.password_set ? undefined : 'text-muted-foreground'}>
                  {c.password_set ? t('credentials.passwordSet') : t('credentials.passwordMissing')}
                </Td>
                <Td>
                  <RefList kind="credential" refs={c.used_by ?? []} agents={agents} />
                </Td>
                {isAdmin && <Td>{!c.managed && <CredentialActions credential={c} agents={agents} />}</Td>}
              </tr>
            ))}
          </tbody>
        </Table>
      </div>
      {creating && <CredentialFormDialog onClose={() => setCreating(false)} />}
    </>
  );
}
