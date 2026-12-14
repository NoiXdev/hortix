import { Link } from '@tanstack/react-router';
import { useT } from '../../i18n/useT.ts';
import { Badge, RelativeTime } from '@noix-dev/brix-react';
import { RunStatusBadge, StatusBadge } from '../../ui/status.tsx';
import { EmptyRow, Table, Td, Th } from '../../ui/table.tsx';
import { sortJobs, type Job } from './sortJobs.ts';

/**
 * JobsTable lists jobs sorted by urgency (sortJobs). `offline` holds the ids
 * of hosts that are not connected: their rows get an "offline" badge;
 * `revoked` the ids of revoked hosts, which get a "revoked" badge instead.
 * `showHost={false}` drops the host column on a host page. Rows link to the
 * job page, keyed by the agent id.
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
  const columns = 6 + (showHost ? 1 : 0);
  return (
    <Table>
      <thead>
        <tr>
          <Th>{t('jobs.columns.health')}</Th>
          {showHost && <Th>{t('jobs.columns.host')}</Th>}
          <Th>{t('jobs.columns.job')}</Th>
          <Th>{t('jobs.columns.lastRun')}</Th>
          <Th>{t('jobs.columns.lastSuccess')}</Th>
          <Th>{t('jobs.columns.nextRun')}</Th>
          <Th>{t('jobs.columns.policy')}</Th>
        </tr>
      </thead>
      <tbody>
        {jobs.length === 0 && <EmptyRow colSpan={columns}>{t('jobs.empty')}</EmptyRow>}
        {sortJobs(jobs).map((job) => (
          <tr key={`${job.agent_id}/${job.name}`}>
            <Td>
              <StatusBadge health={job.health} />
            </Td>
            {showHost && (
              <Td>
                <div className="flex items-center gap-2">
                  <Link to="/agents/$id" params={{ id: job.agent_id }} className="hover:text-primary">
                    {job.agent_name}
                  </Link>
                  {revoked.has(job.agent_id) ? <Badge>{t('jobs.revoked')}</Badge> : offline.has(job.agent_id) && <Badge>{t('jobs.offline')}</Badge>}
                </div>
              </Td>
            )}
            <Td mono>
              <Link to="/jobs/$agent/$job" params={{ agent: job.agent_id, job: job.name }} className="hover:text-primary">
                {job.name}
              </Link>
            </Td>
            <Td>
              {job.last_run ? (
                <span className="inline-flex items-center gap-2">
                  <RunStatusBadge status={job.last_run.status} />
                  <RelativeTime datetime={job.last_run.finished_at ?? job.last_run.started_at} focusable={false} className="font-mono text-sm" />
                </span>
              ) : (
                <span className="text-muted-foreground">{t('jobs.none')}</span>
              )}
            </Td>
            <Td>{job.last_success_at ? <RelativeTime datetime={job.last_success_at} focusable={false} className="font-mono text-sm" /> : <span className="text-muted-foreground">{t('jobs.none')}</span>}</Td>
            <Td>{job.next_run_at ? <RelativeTime datetime={job.next_run_at} focusable={false} className="font-mono text-sm" /> : <span className="text-muted-foreground">{t('jobs.none')}</span>}</Td>
            <Td>
              {job.effective_policy ? (
                <span className="inline-flex items-center gap-2">
                  {job.effective_policy.name}
                  {job.effective_policy.is_default && <Badge>{t('jobs.defaultPolicy')}</Badge>}
                </span>
              ) : (
                <span className="text-muted-foreground">{t('jobs.none')}</span>
              )}
            </Td>
          </tr>
        ))}
      </tbody>
    </Table>
  );
}
