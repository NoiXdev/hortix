import { useQuery } from '@tanstack/react-query';
import { Card, RelativeTime, Table, TableBody, TableCaption, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { Link } from '@tanstack/react-router';
import { agentsQuery, restoresQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { POLL_MS } from '../../lib/queryClient.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { RestoreStateBadge } from '../../ui/status.tsx';
import { RESTORE_POLL_MS, isActive } from './restoreState.ts';

/**
 * RestoresCard is the restore history of a job on its host, newest first:
 * when, the target host, the state, who started it, and a link to the
 * progress page. Refetches every 2 s while a restore is planning or running,
 * otherwise every 15 s.
 */
export function RestoresCard({ agent, job }: { agent: string; job: string }) {
  const t = useT();
  const restores = useQuery({
    ...restoresQuery(agent, job),
    refetchInterval: (q) => ((q.state.data ?? []).some((r) => isActive(r.state)) ? RESTORE_POLL_MS : POLL_MS),
  });
  const agents = useQuery(agentsQuery);
  const hostName = (id: string) => agents.data?.find((a) => a.id === id)?.name ?? id;
  const rows = restores.data ?? [];

  return (
    <section className="flex flex-col gap-3">
      <h2 className="text-base font-semibold">{t('restores.history.title')}</h2>
      <ErrorBanner error={restores.error} />
      {restores.data ? (
        <Card className="py-1">
          <Table>
            <TableCaption className="sr-only">{t('restores.history.title')}</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead>{t('restores.history.started')}</TableHead>
                <TableHead>{t('restores.history.host')}</TableHead>
                <TableHead>{t('restores.history.state')}</TableHead>
                <TableHead>{t('restores.history.by')}</TableHead>
                <TableHead>{null}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.length === 0 && <TableEmpty colspan={5}>{t('restores.history.empty')}</TableEmpty>}
              {rows.map((r) => (
                <TableRow key={r.id}>
                  <TableCell>
                    <RelativeTime datetime={r.started_at ?? r.created_at} focusable={false} className="font-mono text-sm" />
                  </TableCell>
                  <TableCell>{hostName(r.target_agent_id)}</TableCell>
                  <TableCell>
                    <RestoreStateBadge state={r.state} />
                  </TableCell>
                  <TableCell>{r.created_by}</TableCell>
                  <TableCell>
                    <Link to="/restores/$id" params={{ id: r.id }} className="text-primary hover:underline">
                      {t('restores.history.open')}
                    </Link>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Card>
      ) : (
        !restores.error && <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      )}
    </section>
  );
}
