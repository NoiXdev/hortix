import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { PageHeader } from '@noix-dev/brix-react';
import { agentsQuery, policiesQuery, targetsQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import { Badge } from '../../ui/badge.tsx';
import { Button } from '../../ui/button.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { ManagedBadge } from '../../ui/managed-badge.tsx';
import { RefList } from '../../ui/ref-list.tsx';
import { EmptyRow, Table, Td, Th } from '../../ui/table.tsx';
import { retentionText } from '../jobs/retentionText.ts';
import { PolicyActions } from './PolicyActions.tsx';
import { PolicyFormDialog } from './PolicyForm.tsx';

/** PoliciesPage lists the backup policies. Admins create, edit, duplicate,
 *  delete and choose the default; config-managed ones are read-only. */
export function PoliciesPage() {
  const t = useT();
  const { isAdmin } = useSession();
  const policies = useQuery(policiesQuery);
  const targets = useQuery(targetsQuery);
  // Only resolves the job refs of used_by into links; a failure leaves text.
  const agents = useQuery(agentsQuery).data ?? [];
  const [creating, setCreating] = useState(false);
  const [actionError, setActionError] = useState<unknown>(null);
  const rows = policies.data ?? [];
  const columns = isAdmin ? 6 : 5;
  const targetName = (id: string) => targets.data?.find((x) => x.id === id)?.name ?? id;

  return (
    <>
      <PageHeader
        title={t('shell.nav.policies')}
        actions={isAdmin && (
          <Button variant="primary" onClick={() => setCreating(true)}>
            {t('policies.new')}
          </Button>
        )}
      />
      <div className="flex flex-col gap-4">
        <ErrorBanner error={policies.error} />
        <ErrorBanner error={actionError} />
        <Table label={t('shell.nav.policies')}>
          <thead>
            <tr>
              <Th>{t('policies.columns.name')}</Th>
              <Th>{t('policies.columns.schedule')}</Th>
              <Th>{t('policies.columns.targets')}</Th>
              <Th>{t('policies.columns.retention')}</Th>
              <Th>{t('policies.columns.usedBy')}</Th>
              {isAdmin && (
                <Th>
                  <span className="sr-only">{t('common.actions')}</span>
                </Th>
              )}
            </tr>
          </thead>
          <tbody>
            {policies.isPending && <EmptyRow colSpan={columns}>{t('common.loading')}</EmptyRow>}
            {policies.data && rows.length === 0 && <EmptyRow colSpan={columns}>{t('policies.empty')}</EmptyRow>}
            {rows.map((policy) => (
              <tr key={policy.id}>
                <Td>
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium">{policy.name}</span>
                    {policy.default && <Badge>{t('policies.default')}</Badge>}
                    {policy.managed && !policy.config_removed && <ManagedBadge />}
                    {policy.config_removed && <ManagedBadge removed />}
                  </div>
                </Td>
                <Td mono>{policy.schedule}</Td>
                <Td>{(policy.target_ids ?? []).map(targetName).join(', ')}</Td>
                <Td className="text-xs">{retentionText(policy.retention, t)}</Td>
                <Td>
                  <RefList kind="policy" refs={policy.used_by ?? []} agents={agents} />
                </Td>
                {isAdmin && (
                  <Td>
                    <PolicyActions policy={policy} agents={agents} onError={setActionError} />
                  </Td>
                )}
              </tr>
            ))}
          </tbody>
        </Table>
      </div>
      {creating && <PolicyFormDialog onClose={() => setCreating(false)} />}
    </>
  );
}
