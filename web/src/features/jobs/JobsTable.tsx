import { useLayoutEffect, useRef } from 'react';
import { Link } from '@tanstack/react-router';
import { useT } from '../../i18n/useT.ts';
import { Badge, Card, DataTable, RelativeTime, type DataTableColumn } from '@noix-dev/brix-react';
import { RunStatusBadge, StatusBadge } from '../../ui/status.tsx';
import { sortJobs, type Job } from './sortJobs.ts';

/**
 * JobsTable lists jobs sorted by urgency (sortJobs) in a Brix DataTable
 * that adds no sorting of its own. `offline` holds the ids of hosts that
 * are not connected: their rows get an "offline" badge; `revoked` the ids
 * of revoked hosts, which get a "revoked" badge instead. `showHost={false}`
 * drops the host column on a host page. Rows link to the job page, keyed by
 * the agent id.
 */
export function JobsTable({
  jobs,
  offline = new Set<string>(),
  revoked = new Set<string>(),
  showHost = true,
}: {
  jobs: readonly Job[];
  offline?: ReadonlySet<string>;
  revoked?: ReadonlySet<string>;
  showHost?: boolean;
}) {
  const t = useT();
  const name = t('jobs.tableLabel');
  // DataTable writes a name onto its <table> only for a tree; a flat table
  // keeps `aria-label` on its outer box, which names nothing. So the name
  // goes onto the table element here, as DataTable does for a tree, and the
  // list is found like the other tables: getByRole('table', { name }).
  // It runs after every render (no dependency list): setting the name is
  // idempotent, and a <table> DataTable mounts anew (loading, empty, rows)
  // gets it too.
  const root = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    root.current?.querySelector('table')?.setAttribute('aria-label', name);
  });
  const none = <span className="text-muted-foreground">{t('jobs.none')}</span>;
  const columns: DataTableColumn[] = [
    { key: 'health', label: t('jobs.columns.health') },
    ...(showHost ? [{ key: 'host', label: t('jobs.columns.host') }] : []),
    { key: 'job', label: t('jobs.columns.job'), cellClass: 'font-mono' },
    { key: 'lastRun', label: t('jobs.columns.lastRun') },
    { key: 'lastSuccess', label: t('jobs.columns.lastSuccess') },
    { key: 'nextRun', label: t('jobs.columns.nextRun') },
    { key: 'policy', label: t('jobs.columns.policy') },
  ];

  return (
    <Card className="py-1">
      <DataTable<Job>
        ref={root}
        columns={columns}
        rows={sortJobs(jobs)}
        rowKey={(job) => `${job.agent_id}/${job.name}`}
        sort={null}
        columnMenu={false}
        emptyText={t('jobs.empty')}
        cells={{
          health: ({ row: job }) => <StatusBadge health={job.health} />,
          host: ({ row: job }) => (
            <div className="flex items-center gap-2">
              <Link to="/agents/$id" params={{ id: job.agent_id }} className="hover:text-primary">
                {job.agent_name}
              </Link>
              {revoked.has(job.agent_id) ? <Badge>{t('jobs.revoked')}</Badge> : offline.has(job.agent_id) && <Badge>{t('jobs.offline')}</Badge>}
            </div>
          ),
          job: ({ row: job }) => (
            <Link to="/jobs/$agent/$job" params={{ agent: job.agent_id, job: job.name }} className="hover:text-primary">
              {job.name}
            </Link>
          ),
          lastRun: ({ row: job }) =>
            job.last_run ? (
              <span className="inline-flex items-center gap-2">
                <RunStatusBadge status={job.last_run.status} />
                <RelativeTime datetime={job.last_run.finished_at ?? job.last_run.started_at} focusable={false} className="font-mono text-sm" />
              </span>
            ) : (
              none
            ),
          lastSuccess: ({ row: job }) =>
            job.last_success_at ? <RelativeTime datetime={job.last_success_at} focusable={false} className="font-mono text-sm" /> : none,
          nextRun: ({ row: job }) => (job.next_run_at ? <RelativeTime datetime={job.next_run_at} focusable={false} className="font-mono text-sm" /> : none),
          policy: ({ row: job }) =>
            job.effective_policy ? (
              <span className="inline-flex items-center gap-2">
                {job.effective_policy.name}
                {job.effective_policy.is_default && <Badge>{t('jobs.defaultPolicy')}</Badge>}
              </span>
            ) : (
              none
            ),
        }}
      />
    </Card>
  );
}
