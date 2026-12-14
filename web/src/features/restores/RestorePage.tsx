import type { ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link, useParams } from '@tanstack/react-router';
import { AlertTriangle } from 'lucide-react';
import { PageHeader, RelativeTime } from '@noix-dev/brix-react';
import { agentsQuery, restoreQuery } from '../../api/queries.ts';
import { formatDateTime, formatTime } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { RestoreStateBadge } from '../../ui/status.tsx';
import { RestoreLink } from './RestoreLink.tsx';
import { restorePollMs } from './restoreState.ts';

function Detail({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="text-xs font-semibold text-muted-foreground">{label}</dt>
      <dd className="text-sm">{children}</dd>
    </div>
  );
}

/**
 * RestorePage is one restore at /restores/$id, for every signed-in user:
 * the state, the steps that arrived (the agent coalesces progress, so some
 * may be missing), the error, and, derived from the state and not from the
 * last step, a prominent warning when containers may be stopped (an
 * interrupted restore, or a failed one that left some). A safety backup is
 * named; admins can restore from it (the wizard finds it by key: it was
 * written to the job's policy targets, not necessarily to the restored
 * archive's). Refetches every 2 s while planning or
 * running, and stops once the restore ended.
 */
export function RestorePage() {
  const { id } = useParams({ from: '/app/restores/$id' });
  const t = useT();
  const { isAdmin } = useSession();
  const restore = useQuery({ ...restoreQuery(id), refetchInterval: (q) => restorePollMs(q.state.data?.state) });
  const agents = useQuery(agentsQuery);

  if (!restore.data) {
    return (
      <>
        <PageHeader title={t('restores.page.title', { job: '…' })} />
        {restore.error ? <ErrorBanner error={restore.error} /> : <p className="text-sm text-muted-foreground">{t('common.loading')}</p>}
      </>
    );
  }

  const r = restore.data;
  const steps = r.steps ?? [];
  const mayBeStopped = r.state === 'interrupted' || (r.state === 'failed' && r.left_stopped);
  const host = agents.data?.find((a) => a.id === r.target_agent_id)?.name ?? r.target_agent_id;

  return (
    <div className="flex flex-col gap-6">
      <div>
        <PageHeader title={t('restores.page.title', { job: r.job })} />
        <Link to="/jobs/$agent/$job" params={{ agent: r.target_agent_id, job: r.job }} className="-mt-4 text-sm text-muted-foreground hover:text-primary">
          ← {t('restores.page.back', { job: r.job })}
        </Link>
      </div>
      <ErrorBanner error={restore.error} />

      {mayBeStopped && (
        <div role="alert" className="flex gap-3 rounded-md border border-destructive/60 bg-destructive/10 px-4 py-3 text-sm">
          <AlertTriangle className="mt-0.5 h-5 w-5 shrink-0 text-destructive" aria-hidden="true" />
          <div className="flex flex-col gap-1">
            <p className="font-semibold">{t('restores.page.leftStopped.title')}</p>
            <p>{t('restores.page.leftStopped.text')}</p>
          </div>
        </div>
      )}

      <section className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center gap-3">
          <RestoreStateBadge state={r.state} />
          <span className="text-sm text-muted-foreground">{t(`restores.page.outcome.${r.state}`)}</span>
        </div>
        {r.error && (
          <p className="rounded-md border border-border bg-card px-4 py-3 font-mono text-sm">
            <span className="mr-2 font-sans text-xs font-semibold text-muted-foreground">{t('restores.page.error')}</span>
            {r.error}
          </p>
        )}
        <dl className="grid grid-cols-1 gap-4 rounded-lg border border-border bg-card p-4 sm:grid-cols-2 lg:grid-cols-3">
          <Detail label={t('restores.page.host')}>{host}</Detail>
          <Detail label={t('restores.page.archive')}>
            <span className="break-all font-mono">{r.archive_key}</span>
          </Detail>
          <Detail label={t('restores.page.createdBy')}>{r.created_by}</Detail>
          <Detail label={t('restores.page.created')}>
            <RelativeTime datetime={r.created_at} className="font-mono text-sm" />
          </Detail>
          {r.started_at && (
            <Detail label={t('restores.page.started')}>
              <RelativeTime datetime={r.started_at} className="font-mono text-sm" />
            </Detail>
          )}
          {r.finished_at && (
            <Detail label={t('restores.page.finished')}>
              <RelativeTime datetime={r.finished_at} className="font-mono text-sm" />
            </Detail>
          )}
        </dl>
      </section>

      {r.safety_archive_key && (
        <section className="flex flex-col gap-2 rounded-lg border border-border bg-card p-4">
          <h2 className="text-base font-semibold">{t('restores.page.safety.title')}</h2>
          <p className="text-sm">{t('restores.page.safety.text')}</p>
          <p className="break-all font-mono text-sm">{r.safety_archive_key}</p>
          {isAdmin && (
            <p className="text-sm">
              <RestoreLink agent={r.target_agent_id} job={r.job} archive={r.safety_archive_key} preRestore>
                {t('restores.page.safety.restore')}
              </RestoreLink>
            </p>
          )}
        </section>
      )}

      <section className="flex flex-col gap-3">
        <h2 className="text-base font-semibold">{t('restores.page.steps')}</h2>
        {steps.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t('restores.page.noSteps')}</p>
        ) : (
          <ol aria-label={t('restores.page.steps')} className="flex flex-col gap-1.5 text-sm">
            {steps.map((s) => (
              <li key={`${s.at}/${s.stage}/${s.detail}`} className="flex items-baseline gap-3">
                <span>{t(`restores.stage.${s.stage}`, { entry: s.detail })}</span>
                <time dateTime={s.at} title={formatDateTime(s.at)} className="font-mono text-xs text-muted-foreground">
                  {formatTime(s.at)}
                </time>
              </li>
            ))}
          </ol>
        )}
      </section>
    </div>
  );
}
