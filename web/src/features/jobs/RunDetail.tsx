import type { ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link, useParams } from '@tanstack/react-router';
import { Card, PageHeader, RelativeTime, Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { runQuery, targetsQuery } from '../../api/queries.ts';
import { useFormat } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { POLL_MS } from '../../lib/queryClient.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { RunStatusBadge } from '../../ui/status.tsx';
import { formatDuration, runDuration } from './duration.ts';

function Detail({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="text-xs font-semibold text-muted-foreground">{label}</dt>
      <dd className="text-sm">{children}</dd>
    </div>
  );
}

/**
 * RunDetail is one run at /jobs/$agent/$job/runs/$id: status and times,
 * steps with durations, the error, warnings and label problems, the outcome
 * per target, and the archive. `result` is null while the run is running
 * (and for a run the agent never reported on), which the page copes with. A
 * running run refetches every 15 s.
 */
export function RunDetail() {
  const { agent, job, id } = useParams({ from: '/app/jobs/$agent/$job/runs/$id' });
  const t = useT();
  const format = useFormat();
  const run = useQuery({ ...runQuery(id), refetchInterval: (q) => (q.state.data?.status === 'running' ? POLL_MS : false) });
  const targets = useQuery(targetsQuery);
  const back = (
    <Link to="/jobs/$agent/$job" params={{ agent, job }} className="-mt-4 text-sm text-muted-foreground hover:text-primary">
      ← {t('jobPage.run.back', { job })}
    </Link>
  );

  if (!run.data) {
    return (
      <>
        <PageHeader title={t('jobPage.run.title', { job })} />
        {back}
        {run.error ? <ErrorBanner error={run.error} /> : <p className="text-sm text-muted-foreground">{t('common.loading')}</p>}
      </>
    );
  }

  const r = run.data;
  const result = r.result;
  const steps = result?.steps ?? [];
  const outcomes = result?.targets ?? [];
  const warnings = result?.warnings ?? [];
  const problems = result?.problems ?? [];
  const targetName = (tid: string) => targets.data?.find((x) => x.id === tid)?.name ?? tid;

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title={t('jobPage.run.title', { job })} />
      {back}
      <ErrorBanner error={run.error} />

      <dl className="grid gap-4 rounded-lg border border-border bg-card p-4 sm:grid-cols-2 lg:grid-cols-3">
        <Detail label={t('jobPage.run.status')}>
          <RunStatusBadge status={r.status} />
        </Detail>
        <Detail label={t('jobPage.run.trigger')}>{t(`jobPage.runs.triggerKind.${r.trigger}`)}</Detail>
        <Detail label={t('jobPage.runs.duration')}>
          <span className="font-mono">{runDuration(r) ?? t('jobPage.run.running')}</span>
        </Detail>
        <Detail label={t('jobPage.run.started')}>
          <RelativeTime datetime={r.started_at} className="font-mono text-sm" />
        </Detail>
        <Detail label={t('jobPage.run.finished')}>{r.finished_at ? <RelativeTime datetime={r.finished_at} className="font-mono text-sm" /> : <span className="text-muted-foreground">{t('jobPage.run.running')}</span>}</Detail>
        <Detail label={t('jobPage.run.received')}>
          <RelativeTime datetime={r.received_at} className="font-mono text-sm" />
        </Detail>
        <Detail label={t('jobPage.run.archive')}>
          {r.archive_name ? <span className="break-all font-mono text-xs">{r.archive_name}</span> : <span className="text-muted-foreground">{t('jobPage.run.noArchive')}</span>}
        </Detail>
        <Detail label={t('jobPage.run.size')}>
          <span className="font-mono">{r.size_bytes > 0 ? format.bytes(r.size_bytes) : t('jobs.none')}</span>
        </Detail>
      </dl>

      {result?.error && (
        <section role="group" aria-label={t('jobPage.run.error')} className="rounded-md border border-destructive/40 bg-destructive/10 px-4 py-3 text-sm">
          <h2 className="mb-1 text-xs font-semibold text-destructive">{t('jobPage.run.error')}</h2>
          <p className="break-words font-mono text-xs">{result.error}</p>
        </section>
      )}
      {!result && r.status !== 'running' && <p className="text-sm text-muted-foreground">{t('jobPage.run.noResult')}</p>}

      {warnings.length > 0 && (
        <section className="flex flex-col gap-2">
          <h2 className="text-base font-semibold">{t('jobPage.run.warnings')}</h2>
          <ul className="list-disc pl-5 text-sm text-warning">
            {warnings.map((w) => (
              <li key={w}>{w}</li>
            ))}
          </ul>
        </section>
      )}

      {problems.length > 0 && (
        <section className="flex flex-col gap-2">
          <h2 className="text-base font-semibold">{t('jobPage.run.problems')}</h2>
          <ul className="list-disc pl-5 text-sm">
            {problems.map((p) => (
              <li key={`${p.container}/${p.label}/${p.message}`}>
                <span className="font-mono text-xs">
                  {p.container} {p.label}
                </span>{' '}
                {p.message}
              </li>
            ))}
          </ul>
        </section>
      )}

      {steps.length > 0 && (
        <section className="flex flex-col gap-3">
          <h2 className="text-base font-semibold">{t('jobPage.run.steps.title')}</h2>
          <Card className="py-1">
            <Table>
              <TableCaption className="sr-only">{t('jobPage.run.steps.title')}</TableCaption>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('jobPage.run.steps.name')}</TableHead>
                  <TableHead>{t('jobPage.run.steps.result')}</TableHead>
                  <TableHead>{t('jobPage.run.steps.duration')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {steps.map((s, i) => (
                  <TableRow key={`${i}/${s.name}`}>
                    <TableCell className="font-mono">{s.name}</TableCell>
                    <TableCell className="whitespace-normal">
                      <span className="inline-flex flex-wrap items-center gap-2">
                        <span className={s.ok ? 'text-success' : 'text-destructive'}>{s.ok ? t('jobPage.run.steps.ok') : t('jobPage.run.steps.failed')}</span>
                        {s.message && <span className="text-muted-foreground">{s.message}</span>}
                      </span>
                    </TableCell>
                    <TableCell className="font-mono">{formatDuration(s.duration_ms)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </Card>
        </section>
      )}

      {outcomes.length > 0 && (
        <section className="flex flex-col gap-3">
          <h2 className="text-base font-semibold">{t('jobPage.run.targets.title')}</h2>
          <Card className="py-1">
            <Table>
              <TableCaption className="sr-only">{t('jobPage.run.targets.title')}</TableCaption>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('jobPage.run.targets.name')}</TableHead>
                  <TableHead>{t('jobPage.run.targets.outcome')}</TableHead>
                  <TableHead>{t('jobPage.run.targets.deleted')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {outcomes.map((o) => (
                  <TableRow key={o.target_id}>
                    <TableCell>{targetName(o.target_id)}</TableCell>
                    <TableCell className="whitespace-normal">
                      <span className="inline-flex flex-wrap items-center gap-2">
                        <span className={o.uploaded && !o.error ? 'text-success' : 'text-destructive'}>
                          {o.uploaded && !o.error ? t('jobPage.run.targets.uploaded') : t('jobPage.run.targets.failed')}
                        </span>
                        {o.error && <span className="text-muted-foreground">{o.error}</span>}
                      </span>
                    </TableCell>
                    <TableCell className="font-mono">{o.deleted_count}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </Card>
        </section>
      )}
    </div>
  );
}
