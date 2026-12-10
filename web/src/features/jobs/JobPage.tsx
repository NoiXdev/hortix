import { useQuery } from '@tanstack/react-query';
import { Link, useParams } from '@tanstack/react-router';
import { jobQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { POLL_MS } from '../../lib/queryClient.ts';
import { useSession } from '../../lib/session.ts';
import { Badge } from '../../ui/badge.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { PageHeader } from '../../ui/page-header.tsx';
import { StatusBadge } from '../../ui/status.tsx';
import { Table, Td, Th } from '../../ui/table.tsx';
import { ArchivesCard } from '../restores/ArchivesCard.tsx';
import { RestoresCard } from '../restores/RestoresCard.tsx';
import { PolicyCard } from './PolicyCard.tsx';
import { RunList } from './RunList.tsx';
import { RunNowButton } from './RunNowButton.tsx';

/** JobPage is the job's page, keyed by the agent id and the job name:
 *  health, policy, members, label problems and the run history. Refetches
 *  every 15 s. Admins get the policy select and "Run now". */
export function JobPage() {
  const { agent, job: name } = useParams({ from: '/app/jobs/$agent/$job' });
  const t = useT();
  const { isAdmin } = useSession();
  const job = useQuery({ ...jobQuery(agent, name), refetchInterval: POLL_MS });

  if (!job.data) {
    return (
      <>
        <PageHeader title={name} />
        {job.error ? <ErrorBanner error={job.error} /> : <p className="text-sm text-muted-foreground">{t('common.loading')}</p>}
      </>
    );
  }

  const j = job.data;
  const members = j.members ?? [];
  const problems = j.problems ?? [];
  return (
    <div className="flex flex-col gap-6">
      <div>
        <PageHeader title={<span className="font-mono">{j.name}</span>}>{isAdmin && j.present && <RunNowButton agent={agent} job={j.name} />}</PageHeader>
        <div className="-mt-4 flex flex-wrap items-center gap-3 text-sm">
          <StatusBadge health={j.health} />
          <Link to="/agents/$id" params={{ id: j.agent_id }} className="hover:text-primary">
            {j.agent_name}
          </Link>
          {!j.present && <Badge>{t('jobPage.absent')}</Badge>}
        </div>
      </div>
      <ErrorBanner error={job.error} />
      <PolicyCard job={j} />

      <section className="flex flex-col gap-3">
        <h2 className="text-base font-semibold">{t('jobPage.members.title')}</h2>
        <Table label={t('jobPage.members.title')}>
          <thead>
            <tr>
              <Th>{t('jobPage.members.service')}</Th>
              <Th>{t('jobPage.members.container')}</Th>
              <Th>{t('jobPage.members.what')}</Th>
              <Th>{t('jobPage.members.credential')}</Th>
            </tr>
          </thead>
          <tbody>
            {members.length === 0 && (
              <tr>
                <Td colSpan={4} className="py-8 text-center text-muted-foreground">
                  {t('jobPage.members.empty')}
                </Td>
              </tr>
            )}
            {members.map((m) => (
              <tr key={m.container}>
                <Td>{m.service}</Td>
                <Td mono>{m.container}</Td>
                <Td>{(m.what ?? []).join(', ')}</Td>
                <Td mono>{m.credential || t('jobs.none')}</Td>
              </tr>
            ))}
          </tbody>
        </Table>
      </section>

      {problems.length > 0 && (
        <section className="flex flex-col gap-3">
          <h2 className="text-base font-semibold">{t('jobPage.problems.title')}</h2>
          <Table label={t('jobPage.problems.title')}>
            <thead>
              <tr>
                <Th>{t('jobPage.problems.container')}</Th>
                <Th>{t('jobPage.problems.label')}</Th>
                <Th>{t('jobPage.problems.message')}</Th>
              </tr>
            </thead>
            <tbody>
              {problems.map((p) => (
                <tr key={`${p.container}/${p.label}/${p.message}`}>
                  <Td mono>{p.container}</Td>
                  <Td mono>{p.label}</Td>
                  <Td>{p.message}</Td>
                </tr>
              ))}
            </tbody>
          </Table>
        </section>
      )}

      <RunList agent={agent} job={j.name} />
      <ArchivesCard agent={agent} job={j.name} />
      <RestoresCard agent={agent} job={j.name} />
    </div>
  );
}
