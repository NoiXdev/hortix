import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Badge, Button, Card, PageHeader, Table, TableBody, TableCaption, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { targetsQuery } from '../../api/queries.ts';
import { useFormat } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { ManagedBadge } from '../../ui/managed-badge.tsx';
import { RefList } from '../../ui/ref-list.tsx';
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

/** TargetsPage lists the storage targets and how many hosts have their own
 *  key for each. Admins create, edit, duplicate and delete; config-managed
 *  ones are read-only (duplicate and host keys only). */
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
          <Button variant="default" onClick={() => setCreating(true)}>
            {t('targets.new')}
          </Button>
        )}
      />
      <div className="flex flex-col gap-4">
        <ErrorBanner error={targets.error} />
        <Card className="py-1">
          <Table loading={targets.isPending}>
            <TableCaption className="sr-only">{t('shell.nav.targets')}</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead>{t('targets.columns.name')}</TableHead>
                <TableHead>{t('targets.columns.type')}</TableHead>
                <TableHead className="text-right">{t('targets.columns.size')}</TableHead>
                <TableHead>{t('targets.columns.usedBy')}</TableHead>
                {isAdmin && (
                  <TableHead>
                    <span className="sr-only">{t('common.actions')}</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {targets.isPending && <TableEmpty colspan={columns} loading loadingText={t('common.loading')} />}
              {targets.data && rows.length === 0 && <TableEmpty colspan={columns}>{t('targets.empty')}</TableEmpty>}
              {rows.map((target) => (
                <TableRow key={target.id}>
                  <TableCell>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-medium">{target.name}</span>
                      {target.managed && !target.config_removed && <ManagedBadge />}
                      {target.config_removed && <ManagedBadge removed />}
                    </div>
                    {(target.agent_keys?.length ?? 0) > 0 && (
                      <span className="text-xs text-muted-foreground">{t('targets.agentKeys.count', { count: target.agent_keys?.length ?? 0 })}</span>
                    )}
                  </TableCell>
                  <TableCell>
                    <div className="flex flex-col gap-0.5">
                      <Badge className="self-start">{t(`targets.type.${target.type === 'sftp' ? 'sftp' : 's3'}`)}</Badge>
                      <span className="font-mono text-xs text-muted-foreground">{summary(target)}</span>
                    </div>
                  </TableCell>
                  <TableCell className="font-mono text-right">
                    {format.bytes(target.latest_size_bytes)}
                  </TableCell>
                  <TableCell>
                    <RefList kind="target" refs={target.used_by ?? []} />
                  </TableCell>
                  {isAdmin && (
                    <TableCell>
                      <TargetActions target={target} />
                    </TableCell>
                  )}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Card>
      </div>
      {creating && <TargetFormDialog onClose={() => setCreating(false)} />}
    </>
  );
}
