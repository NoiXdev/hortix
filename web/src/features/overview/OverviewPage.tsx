import { useId } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { agentsQuery, jobsQuery, targetsQuery } from '../../api/queries.ts';
import { useFormat } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { POLL_MS } from '../../lib/queryClient.ts';
import { Age } from '../../ui/age.tsx';
import { buttonClass } from '../../ui/buttonStyles.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { PageHeader } from '../../ui/page-header.tsx';
import type { Health } from '../../ui/status.tsx';
import { JobsTable } from '../jobs/JobsTable.tsx';
import type { Job } from '../jobs/sortJobs.ts';

const HEALTHS: Health[] = ['failed', 'warning', 'unknown', 'ok'];
const HEALTH_COLOR: Record<Health, string> = { failed: 'text-destructive', warning: 'text-warning', unknown: 'text-muted-foreground', ok: 'text-success' };

function Tile({ title, children }: { title: string; children: React.ReactNode }) {
  const id = useId();
  return (
    <section aria-labelledby={id} className="rounded-lg border border-border bg-card p-4">
      <h2 id={id} className="mb-2 text-xs font-semibold text-muted-foreground">
        {title}
      </h2>
      {children}
    </section>
  );
}

function countByHealth(jobs: readonly Job[]): Record<Health, number> {
  const counts: Record<Health, number> = { failed: 0, warning: 0, unknown: 0, ok: 0 };
  for (const job of jobs) counts[job.health]++;
  return counts;
}

/** OverviewPage: summary tiles (the offline hosts with their last contact
 *  among them) and every job, urgent first: a failed or missed last run
 *  makes a job failed. Refetches every 15 s; a failed refetch keeps the last
 *  data and shows a banner. */
export function OverviewPage() {
  const t = useT();
  const format = useFormat();
  const agents = useQuery({ ...agentsQuery, refetchInterval: POLL_MS });
  const jobs = useQuery({ ...jobsQuery(), refetchInterval: POLL_MS });
  const targets = useQuery({ ...targetsQuery, refetchInterval: POLL_MS });
  const error = agents.error ?? jobs.error ?? targets.error;

  const title = t('shell.nav.overview');
  if (!agents.data || !jobs.data) {
    return (
      <>
        <PageHeader title={title} />
        {error ? <ErrorBanner error={error} /> : <p className="text-sm text-muted-foreground">{t('common.loading')}</p>}
      </>
    );
  }

  const live = agents.data.filter((a) => !a.revoked);
  if (live.length === 0) {
    return (
      <>
        <PageHeader title={title} />
        <ErrorBanner error={error} />
        <div className="flex flex-col items-start gap-3 rounded-lg border border-border bg-card p-8">
          <h2 className="text-base font-semibold">{t('overview.empty.title')}</h2>
          <p className="text-sm text-muted-foreground">{t('overview.empty.body')}</p>
          <Link to="/agents" className={buttonClass('primary')}>
            {t('overview.empty.cta')}
          </Link>
        </div>
      </>
    );
  }

  const online = live.filter((a) => a.online).length;
  const down = live.filter((a) => !a.online).sort((a, b) => a.name.localeCompare(b.name));
  const offline = new Set(down.map((a) => a.id));
  const revoked = new Set(agents.data.filter((a) => a.revoked).map((a) => a.id));
  const counts = countByHealth(jobs.data);

  return (
    <>
      <PageHeader title={title} />
      <div className="flex flex-col gap-6">
        <ErrorBanner error={error} />
        <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
          <Tile title={t('overview.tiles.agents')}>
            <p className="font-mono text-2xl">
              {online} / {live.length}
            </p>
          </Tile>
          <Tile title={t('overview.tiles.offline')}>
            {down.length > 0 ? (
              <ul className="flex flex-col gap-1 text-sm">
                {down.map((a) => (
                  <li key={a.id} className="flex justify-between gap-3">
                    <Link to="/agents/$id" params={{ id: a.id }} className="hover:text-primary">
                      {a.name}
                    </Link>
                    {a.last_seen_at ? <Age date={a.last_seen_at} /> : <span className="text-muted-foreground">{t('agents.details.never')}</span>}
                  </li>
                ))}
              </ul>
            ) : (
              <p className="text-sm text-muted-foreground">{t('overview.tiles.allOnline')}</p>
            )}
          </Tile>
          <Tile title={t('overview.tiles.jobs')}>
            <ul className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
              {HEALTHS.map((h) => (
                <li key={h} className={HEALTH_COLOR[h]}>
                  <span className="font-mono text-2xl">{counts[h]}</span> <span>{t(`status.${h}`)}</span>
                </li>
              ))}
            </ul>
          </Tile>
          <Tile title={t('overview.tiles.sizes')}>
            {targets.data && targets.data.length > 0 ? (
              <ul className="flex flex-col gap-1 text-sm">
                {targets.data.map((target) => (
                  <li key={target.id} className="flex justify-between gap-3">
                    <span>{target.name}</span>
                    <span className="font-mono">{format.bytes(target.latest_size_bytes)}</span>
                  </li>
                ))}
              </ul>
            ) : (
              <p className="text-sm text-muted-foreground">{targets.error && !targets.data ? t('overview.tiles.targetsUnavailable') : t('overview.tiles.noTargets')}</p>
            )}
          </Tile>
        </div>
        <section className="flex flex-col gap-3">
          <h2 className="text-base font-semibold">{t('overview.jobsTitle')}</h2>
          <JobsTable jobs={jobs.data} offline={offline} revoked={revoked} />
        </section>
      </div>
    </>
  );
}
