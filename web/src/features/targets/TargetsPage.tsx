import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { PageHeader } from '@noix-dev/brix-react';
import { targetsQuery } from '../../api/queries.ts';
import { useFormat } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import { Badge } from '../../ui/badge.tsx';
import { Button } from '../../ui/button.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { ManagedBadge } from '../../ui/managed-badge.tsx';
import { RefList } from '../../ui/ref-list.tsx';
import { EmptyRow, Table, Td, Th } from '../../ui/table.tsx';
import { TargetActions } from './TargetActions.tsx';
import { TargetFormDialog } from './TargetForm.tsx';
import type { Target } from './targetModel.ts';

/** summary is the one-line address of a target: the bucket and prefix, or the sftp:// URL. */
function summary(target: Target): string {
  if (target.type === 'sftp' && target.sftp) {
    const { user, host, port, path } = target.sftp;
    return `sftp://${user}@${host}:${port || 22}${path.startsWith('/') ? '' : '/'}${path}`;
  }
  return `${target.s3?.bucket ?? ''}${target.s3?.prefix ? `/${target.s3.prefix}` : ''}`;
}

/** TargetsPage lists the storage targets. Admins create, edit, duplicate and
 *  delete; config-managed ones are read-only (duplicate only). */
export function TargetsPage() {
  const t = useT();
  const format = useFormat();
  const { isAdmin } = useSession();
  const targets = useQuery(targetsQuery);
  const [creating, setCreating] = useState(false);
  const rows = targets.data ?? [];
  const columns = isAdmin ? 5 : 4;

  return (
    <>
      <PageHeader
        title={t('shell.nav.targets')}
        actions={isAdmin && (
          <Button variant="primary" onClick={() => setCreating(true)}>
            {t('targets.new')}
          </Button>
        )}
      />
      <div className="flex flex-col gap-4">
        <ErrorBanner error={targets.error} />
        <Table label={t('shell.nav.targets')}>
          <thead>
            <tr>
              <Th>{t('targets.columns.name')}</Th>
              <Th>{t('targets.columns.type')}</Th>
              <Th className="text-right">{t('targets.columns.size')}</Th>
              <Th>{t('targets.columns.usedBy')}</Th>
              {isAdmin && (
                <Th>
                  <span className="sr-only">{t('common.actions')}</span>
                </Th>
              )}
            </tr>
          </thead>
          <tbody>
            {targets.isPending && <EmptyRow colSpan={columns}>{t('common.loading')}</EmptyRow>}
            {targets.data && rows.length === 0 && <EmptyRow colSpan={columns}>{t('targets.empty')}</EmptyRow>}
            {rows.map((target) => (
              <tr key={target.id}>
                <Td>
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium">{target.name}</span>
                    {target.managed && !target.config_removed && <ManagedBadge />}
                    {target.config_removed && <ManagedBadge removed />}
                  </div>
                </Td>
                <Td>
                  <div className="flex flex-col gap-0.5">
                    <Badge className="self-start">{t(`targets.type.${target.type === 'sftp' ? 'sftp' : 's3'}`)}</Badge>
                    <span className="font-mono text-xs text-muted-foreground">{summary(target)}</span>
                  </div>
                </Td>
                <Td mono className="text-right">
                  {format.bytes(target.latest_size_bytes)}
                </Td>
                <Td>
                  <RefList kind="target" refs={target.used_by ?? []} />
                </Td>
                {isAdmin && (
                  <Td>
                    <TargetActions target={target} />
                  </Td>
                )}
              </tr>
            ))}
          </tbody>
        </Table>
      </div>
      {creating && <TargetFormDialog onClose={() => setCreating(false)} />}
    </>
  );
}
