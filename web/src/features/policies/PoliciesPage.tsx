import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Badge, Button, Card, PageHeader, Table, TableBody, TableCaption, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { agentsQuery, policiesQuery, targetsQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { ManagedBadge } from '../../ui/managed-badge.tsx';
import { RefList } from '../../ui/ref-list.tsx';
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
          <Button variant="default" onClick={() => setCreating(true)}>
            {t('policies.new')}
          </Button>
        )}
      />
      <div className="flex flex-col gap-4">
        <ErrorBanner error={policies.error} />
        <ErrorBanner error={actionError} />
        <Card className="py-1">
          <Table loading={policies.isPending}>
            <TableCaption className="sr-only">{t('shell.nav.policies')}</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead>{t('policies.columns.name')}</TableHead>
                <TableHead>{t('policies.columns.schedule')}</TableHead>
                <TableHead>{t('policies.columns.targets')}</TableHead>
                <TableHead>{t('policies.columns.retention')}</TableHead>
                <TableHead>{t('policies.columns.usedBy')}</TableHead>
                {isAdmin && (
                  <TableHead>
                    <span className="sr-only">{t('common.actions')}</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {policies.isPending && <TableEmpty colspan={columns} loading loadingText={t('common.loading')} />}
              {policies.data && rows.length === 0 && <TableEmpty colspan={columns}>{t('policies.empty')}</TableEmpty>}
              {rows.map((policy) => (
                <TableRow key={policy.id}>
                  <TableCell>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-medium">{policy.name}</span>
                      {policy.default && <Badge>{t('policies.default')}</Badge>}
                      {policy.managed && !policy.config_removed && <ManagedBadge />}
                      {policy.config_removed && <ManagedBadge removed />}
                    </div>
                  </TableCell>
                  <TableCell className="font-mono">{policy.schedule}</TableCell>
                  <TableCell>{(policy.target_ids ?? []).map(targetName).join(', ')}</TableCell>
                  <TableCell className="text-xs">{retentionText(policy.retention, t)}</TableCell>
                  <TableCell>
                    <RefList kind="policy" refs={policy.used_by ?? []} agents={agents} />
                  </TableCell>
                  {isAdmin && (
                    <TableCell>
                      <PolicyActions policy={policy} agents={agents} onError={setActionError} />
                    </TableCell>
                  )}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Card>
      </div>
      {creating && <PolicyFormDialog onClose={() => setCreating(false)} />}
    </>
  );
}
