import { useQuery } from '@tanstack/react-query';
import { RelativeTime } from '@noix-dev/brix-react';
import { Link } from '@tanstack/react-router';
import { agentsQuery, restoresQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { POLL_MS } from '../../lib/queryClient.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { RestoreStateBadge } from '../../ui/status.tsx';
import { EmptyRow, Table, Td, Th } from '../../ui/table.tsx';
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
        <Table label={t('restores.history.title')}>
          <thead>
            <tr>
              <Th>{t('restores.history.started')}</Th>
              <Th>{t('restores.history.host')}</Th>
              <Th>{t('restores.history.state')}</Th>
              <Th>{t('restores.history.by')}</Th>
              <Th>{null}</Th>
            </tr>
          </thead>
          <tbody>
            {rows.length === 0 && <EmptyRow colSpan={5}>{t('restores.history.empty')}</EmptyRow>}
            {rows.map((r) => (
              <tr key={r.id}>
                <Td>
                  <RelativeTime datetime={r.started_at ?? r.created_at} focusable={false} className="font-mono text-sm" />
                </Td>
                <Td>{hostName(r.target_agent_id)}</Td>
                <Td>
                  <RestoreStateBadge state={r.state} />
                </Td>
                <Td>{r.created_by}</Td>
                <Td>
                  <Link to="/restores/$id" params={{ id: r.id }} className="text-primary hover:underline">
                    {t('restores.history.open')}
                  </Link>
                </Td>
              </tr>
            ))}
          </tbody>
        </Table>
      ) : (
        !restores.error && <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      )}
    </section>
  );
}
