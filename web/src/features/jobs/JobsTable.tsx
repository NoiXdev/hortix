import { Link } from '@tanstack/react-router';
import { jobPath } from '../../api/refs.ts';
import { useT } from '../../i18n/useT.ts';
import { Age } from '../../ui/age.tsx';
import { Badge } from '../../ui/badge.tsx';
import { StatusBadge } from '../../ui/status.tsx';
import { EmptyRow, Table, Td, Th } from '../../ui/table.tsx';
import { sortJobs, type Job } from './sortJobs.ts';

type RunStatus = NonNullable<Job['last_run']>['status'];

const RUN_COLOR: Record<RunStatus, string> = {
  running: 'text-muted',
  ok: 'text-ok',
  partial: 'text-warn',
  failed: 'text-fail',
  skipped_busy: 'text-warn',
};

/**
 * JobsTable lists jobs sorted by urgency (sortJobs). `offline` holds the ids
 * of hosts that are not connected: their rows get an "offline" badge.
 * `showHost={false}` drops the host column on a host page. Rows link to the
 * job page, keyed by the agent id.
 */
export function JobsTable({ jobs, offline = new Set<string>(), showHost = true }: { jobs: readonly Job[]; offline?: ReadonlySet<string>; showHost?: boolean }) {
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
                  <Link to="/agents/$id" params={{ id: job.agent_id }} className="hover:text-accent">
                    {job.agent_name}
                  </Link>
                  {offline.has(job.agent_id) && <Badge>{t('jobs.offline')}</Badge>}
                </div>
              </Td>
            )}
            <Td mono>
              <a href={jobPath(job.agent_id, job.name)} className="hover:text-accent">
                {job.name}
              </a>
            </Td>
            <Td>
              {job.last_run ? (
                <span className="inline-flex items-center gap-2">
                  <span className={RUN_COLOR[job.last_run.status]}>{t(`jobs.runStatus.${job.last_run.status}`)}</span>
                  <Age date={job.last_run.finished_at ?? job.last_run.started_at} />
                </span>
              ) : (
                <span className="text-muted">{t('jobs.none')}</span>
              )}
            </Td>
            <Td>{job.last_success_at ? <Age date={job.last_success_at} /> : <span className="text-muted">{t('jobs.none')}</span>}</Td>
            <Td>{job.next_run_at ? <Age date={job.next_run_at} /> : <span className="text-muted">{t('jobs.none')}</span>}</Td>
            <Td>
              {job.effective_policy ? (
                <span className="inline-flex items-center gap-2">
                  {job.effective_policy.name}
                  {job.effective_policy.is_default && <Badge>{t('jobs.defaultPolicy')}</Badge>}
                </span>
              ) : (
                <span className="text-muted">{t('jobs.none')}</span>
              )}
            </Td>
          </tr>
        ))}
      </tbody>
    </Table>
  );
}
