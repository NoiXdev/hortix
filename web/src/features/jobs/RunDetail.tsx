import type { ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useParams } from '@tanstack/react-router';
import { Callout, Card, DescriptionList, PageHeader, RelativeTime, Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { runQuery, targetsQuery } from '../../api/queries.ts';
import { useFormat } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { POLL_MS } from '../../lib/queryClient.ts';
import { useRouteNavigate } from '../../lib/routeNavigate.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { RunStatusBadge } from '../../ui/status.tsx';
import { manifestRecipients } from './manifestRecipients.ts';
import { formatDuration, runDuration } from './duration.ts';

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
  const onNavigate = useRouteNavigate();
  // The page header's back link, to the job's page.
  const back = { backTo: `/jobs/${encodeURIComponent(agent)}/${encodeURIComponent(job)}`, backLabel: t('jobPage.run.back', { job }), onNavigate };

  if (!run.data) {
    return (
      <>
        <PageHeader title={t('jobPage.run.title', { job })} {...back} />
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
  const recipients = manifestRecipients(result?.manifest);
  // A run that wrote no archive (a failed one) has no manifest and nothing
  // was encrypted, so it gets no recipients section.
  const archived = result?.manifest != null;
  const targetName = (tid: string) => targets.data?.find((x) => x.id === tid)?.name ?? tid;
  // The facts as text where they are text; the rest drawn by the list's
  // `value` render prop, by key.
  const drawn: Record<string, ReactNode> = {
    status: <RunStatusBadge status={r.status} />,
    started: <RelativeTime datetime={r.started_at} className="font-mono text-sm" />,
    finished: r.finished_at ? <RelativeTime datetime={r.finished_at} className="font-mono text-sm" /> : undefined,
    received: <RelativeTime datetime={r.received_at} className="font-mono text-sm" />,
  };

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title={t('jobPage.run.title', { job })} {...back} />
      <ErrorBanner error={run.error} />

      <Card>
        <DescriptionList
          className="px-4"
          columns={3}
          items={[
            { key: 'status', label: t('jobPage.run.status') },
            { key: 'trigger', label: t('jobPage.run.trigger'), value: t(`jobPage.runs.triggerKind.${r.trigger}`) },
            { key: 'duration', label: t('jobPage.runs.duration'), value: runDuration(r) ?? t('jobPage.run.running') },
            { key: 'started', label: t('jobPage.run.started') },
            { key: 'finished', label: t('jobPage.run.finished'), value: t('jobPage.run.running') },
            { key: 'received', label: t('jobPage.run.received') },
            { key: 'archive', label: t('jobPage.run.archive'), value: r.archive_name || t('jobPage.run.noArchive'), copy: !!r.archive_name },
            { key: 'size', label: t('jobPage.run.size'), value: r.size_bytes > 0 ? format.bytes(r.size_bytes) : t('jobs.none') },
          ]}
          value={(item) => drawn[item.key ?? '']}
        />
      </Card>

      {archived && (
        <section aria-label={t('jobPage.run.recipients.title')} className="flex flex-col gap-2">
          <h2 className="text-base font-semibold">{t('jobPage.run.recipients.title')}</h2>
          {recipients ? (
            <ul className="flex flex-col gap-1">
              {recipients.map((k) => (
                <li key={k} className="break-all font-mono text-xs">
                  {k}
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-sm text-muted-foreground">{t('jobPage.run.recipients.notRecorded')}</p>
          )}
        </section>
      )}

      {result?.error && (
        <Callout tone="danger" role="group" aria-label={t('jobPage.run.error')} title={t('jobPage.run.error')} titleAs="h2">
          <p className="break-words font-mono text-xs">{result.error}</p>
        </Callout>
      )}
      {!result && r.status !== 'running' && <p className="text-sm text-muted-foreground">{t('jobPage.run.noResult')}</p>}

      {warnings.length > 0 && (
        <Callout tone="warning" title={t('jobPage.run.warnings')} titleAs="h2">
          <ul className="list-disc pl-5">
            {warnings.map((w) => (
              <li key={w}>{w}</li>
            ))}
          </ul>
        </Callout>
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
