import { useInfiniteQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { jobRunsQuery } from '../../api/queries.ts';
import { formatDateTime, useFormat } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { POLL_MS } from '../../lib/queryClient.ts';
import { Button, Card, RelativeTime, Table, TableBody, TableCaption, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { RunStatusBadge } from '../../ui/status.tsx';
import { runDuration } from './duration.ts';

// expectedAt is a missed run's slot, to the minute, in the browser's zone:
// "2026-12-09 04:00". The full timestamp is the tooltip.
const expectedAt = (date: string) => formatDateTime(date).slice(0, 16).replace('T', ' ');

/**
 * RunList: a job's runs, newest first, 50 per page. A missed run (a
 * scheduled slot the agent never reported) says when it was expected and has
 * no detail link, as there is no result to show. "Load more" follows
 * `next_cursor` and appends; a run that two pages both carry (a refetch
 * moved the page edge) is shown once, by id. Refetches every 15 s; a failed
 * refetch keeps the rows and shows a banner.
 */
export function RunList({ agent, job }: { agent: string; job: string }) {
  const t = useT();
  const format = useFormat();
  const runs = useInfiniteQuery({ ...jobRunsQuery(agent, job), refetchInterval: POLL_MS });
  const seen = new Set<string>();
  const rows = (runs.data?.pages ?? [])
    .flatMap((page) => page.runs ?? [])
    .filter((r) => !seen.has(r.id) && !!seen.add(r.id));

  return (
    <section className="flex flex-col gap-3">
      <h2 className="text-base font-semibold">{t('jobPage.runs.title')}</h2>
      <ErrorBanner error={runs.error} />
      {runs.data ? (
        <Card className="py-1">
          <Table>
            <TableCaption className="sr-only">{t('jobPage.runs.title')}</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead>{t('jobPage.runs.started')}</TableHead>
                <TableHead>{t('jobPage.runs.trigger')}</TableHead>
                <TableHead>{t('jobPage.runs.status')}</TableHead>
                <TableHead>{t('jobPage.runs.duration')}</TableHead>
                <TableHead>{t('jobPage.runs.size')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.length === 0 && <TableEmpty colspan={5}>{t('jobPage.runs.empty')}</TableEmpty>}
              {rows.map((r) => (
                <TableRow key={r.id}>
                  <TableCell>
                    {r.status === 'missed' ? (
                      <RelativeTime datetime={r.started_at} focusable={false} className="font-mono text-sm" />
                    ) : (
                      <Link to="/jobs/$agent/$job/runs/$id" params={{ agent, job, id: r.id }} className="hover:text-primary">
                        <RelativeTime datetime={r.started_at} focusable={false} className="font-mono text-sm" />
                      </Link>
                    )}
                  </TableCell>
                  <TableCell>{t(`jobPage.runs.triggerKind.${r.trigger}`)}</TableCell>
                  <TableCell>
                    {r.status === 'missed' ? (
                      <span title={formatDateTime(r.started_at)}>
                        <RunStatusBadge status="missed" label={t('jobPage.runs.missedAt', { time: expectedAt(r.started_at) })} />
                      </span>
                    ) : (
                      <RunStatusBadge status={r.status} />
                    )}
                  </TableCell>
                  <TableCell className="font-mono">{r.status === 'missed' ? t('jobs.none') : (runDuration(r) ?? t('jobs.none'))}</TableCell>
                  <TableCell className="font-mono">{r.size_bytes > 0 ? format.bytes(r.size_bytes) : t('jobs.none')}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Card>
      ) : (
        !runs.error && <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      )}
      {runs.hasNextPage && (
        <div>
          <Button variant="outline" loading={runs.isFetchingNextPage} onClick={() => void runs.fetchNextPage()}>
            {t('jobPage.runs.loadMore')}
          </Button>
        </div>
      )}
    </section>
  );
}
