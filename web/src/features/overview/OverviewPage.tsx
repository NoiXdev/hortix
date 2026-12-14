import { useQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { Button, EmptyState, PageHeader, RelativeTime, Section, SectionContent, SectionHeader, SectionTitle, StatSummary, StatTile } from '@noix-dev/brix-react';
import { agentsQuery, jobsQuery, targetsQuery } from '../../api/queries.ts';
import { useFormat } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { POLL_MS } from '../../lib/queryClient.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { HEALTH_TONE, type Health } from '../../ui/healthTone.ts';
import { JobsTable } from '../jobs/JobsTable.tsx';
import type { Job } from '../jobs/sortJobs.ts';

const HEALTHS: Health[] = ['failed', 'warning', 'unknown', 'ok'];

function countByHealth(jobs: readonly Job[]): Record<Health, number> {
  const counts: Record<Health, number> = { failed: 0, warning: 0, unknown: 0, ok: 0 };
  for (const job of jobs) counts[job.health]++;
  return counts;
}

/** OverviewPage: Brix stat tiles (hosts online, jobs per health, each in
 *  its status tone while it counts any), the offline hosts with their last
 *  contact, the latest backup size per target, and every job, urgent
 *  first: a failed or missed last run makes a job failed. Refetches every 15 s; a failed refetch keeps the last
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
      <div className="flex flex-col gap-6">
        <PageHeader title={title} />
        <ErrorBanner error={error} />
        <EmptyState
          title={t('overview.empty.title')}
          titleAs="h2"
          description={t('overview.empty.body')}
          actions={
            <Button asChild>
              <Link to="/agents">{t('overview.empty.cta')}</Link>
            </Button>
          }
        />
      </div>
    );
  }

  const online = live.filter((a) => a.online).length;
  const down = live.filter((a) => !a.online).sort((a, b) => a.name.localeCompare(b.name));
  const offline = new Set(down.map((a) => a.id));
  const revoked = new Set(agents.data.filter((a) => a.revoked).map((a) => a.id));
  const counts = countByHealth(jobs.data);

  // A counter is toned only while it counts something: a zero is no news.
  return (
    <div className="flex flex-col gap-6">
      <PageHeader title={title} />
      <ErrorBanner error={error} />
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-5">
        <StatTile
          label={t('overview.tiles.agents')}
          value={`${online} / ${live.length}`}
          state={down.length > 0 ? { label: t('overview.tiles.offlineCount', { count: down.length }), tone: 'warning' } : undefined}
          valueTone
        />
        {HEALTHS.map((h) => (
          <StatTile
            key={h}
            label={t(`overview.tiles.health.${h}`)}
            value={counts[h]}
            state={counts[h] > 0 ? { label: t(`status.${h}`), tone: HEALTH_TONE[h] } : undefined}
            valueTone
          />
        ))}
      </div>
      <div className="grid gap-4 md:grid-cols-2">
        <Section region>
          <SectionHeader>
            <SectionTitle as="h2">{t('overview.tiles.offline')}</SectionTitle>
          </SectionHeader>
          <SectionContent>
            {down.length > 0 ? (
              <ul className="flex flex-col gap-1">
                {down.map((a) => (
                  <li key={a.id} className="flex justify-between gap-3">
                    <Link to="/agents/$id" params={{ id: a.id }} className="hover:text-primary">
                      {a.name}
                    </Link>
                    {a.last_seen_at ? <RelativeTime datetime={a.last_seen_at} className="font-mono text-sm" /> : <span className="text-muted-foreground">{t('agents.details.never')}</span>}
                  </li>
                ))}
              </ul>
            ) : (
              <p className="text-muted-foreground">{t('overview.tiles.allOnline')}</p>
            )}
          </SectionContent>
        </Section>
        <Section region>
          <SectionHeader>
            <SectionTitle as="h2">{t('overview.tiles.sizes')}</SectionTitle>
          </SectionHeader>
          <SectionContent>
            {targets.data && targets.data.length > 0 ? (
              <StatSummary>
                {targets.data.map((target) => (
                  <StatTile key={target.id} size="summary" label={target.name} value={format.bytes(target.latest_size_bytes)} />
                ))}
              </StatSummary>
            ) : (
              <p className="text-muted-foreground">{targets.error && !targets.data ? t('overview.tiles.targetsUnavailable') : t('overview.tiles.noTargets')}</p>
            )}
          </SectionContent>
        </Section>
      </div>
      <section className="flex flex-col gap-3">
        <h2 className="text-base font-semibold">{t('overview.jobsTitle')}</h2>
        <JobsTable jobs={jobs.data} offline={offline} revoked={revoked} />
      </section>
    </div>
  );
}
