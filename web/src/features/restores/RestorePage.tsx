import type { ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useParams } from '@tanstack/react-router';
import { Check, CircleDashed, Loader, X } from 'lucide-react';
import {
  Callout,
  Card,
  DescriptionList,
  PageHeader,
  RelativeTime,
  Section,
  SectionContent,
  SectionHeader,
  SectionTitle,
  Timeline,
  type StateTone,
  type TimelineItem,
} from '@noix-dev/brix-react';
import { agentsQuery, restoreQuery } from '../../api/queries.ts';
import { formatDateTime, formatTime } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { useRouteNavigate } from '../../lib/routeNavigate.ts';
import { useSession } from '../../lib/session.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { RestoreStateBadge } from '../../ui/status.tsx';
import { RestoreLink } from './RestoreLink.tsx';
import { restorePollMs, stepState, type StepState } from './restoreState.ts';

// A step's state as the tone of its Timeline marker, and a glyph of its
// own, so the state is not told by colour alone.
const STEP_TONE: Record<StepState, StateTone> = { done: 'success', active: 'warning', failed: 'danger', unknown: 'neutral' };
const STEP_GLYPH: Record<StepState, typeof Check> = { done: Check, active: Loader, failed: X, unknown: CircleDashed };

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
  const onNavigate = useRouteNavigate();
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
  const states = new Map<string, StepState>();
  const entries: TimelineItem[] = steps.map((s, i) => {
    const id = `${i}/${s.at}/${s.stage}/${s.detail}`;
    const state = stepState(i, steps.length, r.state);
    states.set(id, state);
    return { id, at: s.at, text: t(`restores.stage.${s.stage}`, { entry: s.detail }), tone: STEP_TONE[state] };
  });
  // The facts as text where they are text; the times drawn by the list's
  // `value` render prop, by key.
  const drawn: Record<string, ReactNode> = {
    archive: <span className="break-all font-mono">{r.archive_key}</span>,
    created: <RelativeTime datetime={r.created_at} className="font-mono text-sm" />,
    started: r.started_at ? <RelativeTime datetime={r.started_at} className="font-mono text-sm" /> : undefined,
    finished: r.finished_at ? <RelativeTime datetime={r.finished_at} className="font-mono text-sm" /> : undefined,
  };

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        title={t('restores.page.title', { job: r.job })}
        backTo={`/jobs/${encodeURIComponent(r.target_agent_id)}/${encodeURIComponent(r.job)}`}
        backLabel={t('restores.page.back', { job: r.job })}
        onNavigate={onNavigate}
        badges={<RestoreStateBadge state={r.state} />}
        description={t(`restores.page.outcome.${r.state}`)}
      />
      <ErrorBanner error={restore.error} />

      {mayBeStopped && (
        <Callout tone="danger" role="alert" title={t('restores.page.leftStopped.title')}>
          <p>{t('restores.page.leftStopped.text')}</p>
        </Callout>
      )}

      {r.error && (
        <Callout tone="danger" title={t('restores.page.error')}>
          <p className="break-words font-mono">{r.error}</p>
        </Callout>
      )}

      <Card>
        <DescriptionList
          className="px-4"
          columns={3}
          items={[
            { key: 'host', label: t('restores.page.host'), value: host },
            { key: 'archive', label: t('restores.page.archive'), value: r.archive_key, copy: true },
            { key: 'createdBy', label: t('restores.page.createdBy'), value: r.created_by },
            { key: 'created', label: t('restores.page.created') },
            ...(r.started_at ? [{ key: 'started', label: t('restores.page.started') }] : []),
            ...(r.finished_at ? [{ key: 'finished', label: t('restores.page.finished') }] : []),
          ]}
          value={(item) => drawn[item.key ?? '']}
        />
      </Card>

      {r.safety_archive_key && (
        <Section region>
          <SectionHeader>
            <SectionTitle as="h2">{t('restores.page.safety.title')}</SectionTitle>
          </SectionHeader>
          <SectionContent className="flex flex-col gap-3">
            <p>{t('restores.page.safety.text')}</p>
            <p className="break-all font-mono">{r.safety_archive_key}</p>
            {isAdmin && (
              <p>
                <RestoreLink agent={r.target_agent_id} job={r.job} archive={r.safety_archive_key} preRestore>
                  {t('restores.page.safety.restore')}
                </RestoreLink>
              </p>
            )}
          </SectionContent>
        </Section>
      )}

      <Section region>
        <SectionHeader>
          <SectionTitle as="h2">{t('restores.page.steps')}</SectionTitle>
        </SectionHeader>
        <SectionContent>
          <Timeline
            items={entries}
            groupByDay={false}
            label={t('restores.page.steps')}
            action={({ item }) =>
              // The clock time leads each step, so the sequence reads at a
              // glance; the Timeline's relative time stays after it.
              item.at === undefined ? (
                item.text
              ) : (
                <>
                  <time dateTime={String(item.at)} title={formatDateTime(String(item.at))} className="mr-2 font-mono text-xs text-muted-foreground">
                    {formatTime(String(item.at))}
                  </time>
                  {item.text}
                </>
              )
            }
            icon={({ item }) => {
              const Glyph = STEP_GLYPH[states.get(String(item.id)) ?? 'unknown'];
              return <Glyph aria-hidden="true" />;
            }}
            empty={<p className="text-muted-foreground">{t('restores.page.noSteps')}</p>}
          />
        </SectionContent>
      </Section>
    </div>
  );
}
