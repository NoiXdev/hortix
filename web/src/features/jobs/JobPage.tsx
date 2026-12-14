import { useQuery } from '@tanstack/react-query';
import { useParams } from '@tanstack/react-router';
import { Badge, Card, PageHeader, Table, TableBody, TableCaption, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { jobQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { POLL_MS } from '../../lib/queryClient.ts';
import { useRouteNavigate } from '../../lib/routeNavigate.ts';
import { useSession } from '../../lib/session.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { StatusBadge } from '../../ui/status.tsx';
import { ArchivesCard } from '../restores/ArchivesCard.tsx';
import { RestoresCard } from '../restores/RestoresCard.tsx';
import { PolicyCard } from './PolicyCard.tsx';
import { RunList } from './RunList.tsx';
import { RunNowButton } from './RunNowButton.tsx';

/** JobPage is the job's page, keyed by the agent id and the job name:
 *  the page header (health and presence beside the name, a back link to
 *  the host), policy, members, label problems and the run history. Refetches
 *  every 15 s. Admins get the policy select and "Run now". */
export function JobPage() {
  const { agent, job: name } = useParams({ from: '/app/jobs/$agent/$job' });
  const t = useT();
  const { isAdmin } = useSession();
  const onNavigate = useRouteNavigate();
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
      <PageHeader
        title={<span className="font-mono">{j.name}</span>}
        backTo={`/agents/${encodeURIComponent(j.agent_id)}`}
        backLabel={j.agent_name}
        onNavigate={onNavigate}
        badges={
          <>
            <StatusBadge health={j.health} />
            {!j.present && <Badge>{t('jobPage.absent')}</Badge>}
          </>
        }
        actions={isAdmin && j.present && <RunNowButton agent={agent} job={j.name} />}
      />
      <ErrorBanner error={job.error} />
      <PolicyCard job={j} />

      <section className="flex flex-col gap-3">
        <h2 className="text-base font-semibold">{t('jobPage.members.title')}</h2>
        <Card className="py-1">
          <Table>
            <TableCaption className="sr-only">{t('jobPage.members.title')}</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead>{t('jobPage.members.service')}</TableHead>
                <TableHead>{t('jobPage.members.container')}</TableHead>
                <TableHead>{t('jobPage.members.what')}</TableHead>
                <TableHead>{t('jobPage.members.credential')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {members.length === 0 && <TableEmpty colspan={4}>{t('jobPage.members.empty')}</TableEmpty>}
              {members.map((m) => (
                <TableRow key={m.container}>
                  <TableCell>{m.service}</TableCell>
                  <TableCell className="font-mono">{m.container}</TableCell>
                  <TableCell className="whitespace-normal">{(m.what ?? []).join(', ')}</TableCell>
                  <TableCell className="font-mono">{m.credential || t('jobs.none')}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Card>
      </section>

      {problems.length > 0 && (
        <section className="flex flex-col gap-3">
          <h2 className="text-base font-semibold">{t('jobPage.problems.title')}</h2>
          <Card className="py-1">
            <Table>
              <TableCaption className="sr-only">{t('jobPage.problems.title')}</TableCaption>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('jobPage.problems.container')}</TableHead>
                  <TableHead>{t('jobPage.problems.label')}</TableHead>
                  <TableHead>{t('jobPage.problems.message')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {problems.map((p) => (
                  <TableRow key={`${p.container}/${p.label}/${p.message}`}>
                    <TableCell className="font-mono">{p.container}</TableCell>
                    <TableCell className="font-mono">{p.label}</TableCell>
                    <TableCell className="whitespace-normal">{p.message}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </Card>
        </section>
      )}

      <RunList agent={agent} job={j.name} />
      <ArchivesCard agent={agent} job={j.name} />
      <RestoresCard agent={agent} job={j.name} />
    </div>
  );
}
