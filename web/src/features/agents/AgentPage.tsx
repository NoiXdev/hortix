import { useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams } from '@tanstack/react-router';
import { PageHeader } from '@noix-dev/brix-react';
import { api, unwrap } from '../../api/client.ts';
import { agentQuery, jobsQuery } from '../../api/queries.ts';
import { formatDateTime, useFormat } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { POLL_MS } from '../../lib/queryClient.ts';
import { useSession } from '../../lib/session.ts';
import { Age } from '../../ui/age.tsx';
import { Badge } from '../../ui/badge.tsx';
import { Button } from '../../ui/button.tsx';
import { useConfirm } from '../../lib/confirm.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { Table, Td, Th } from '../../ui/table.tsx';
import { useToast } from '../../lib/toast.ts';
import { JobsTable } from '../jobs/JobsTable.tsx';
import { RenameForm } from './RenameForm.tsx';

function Detail({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="text-xs font-semibold text-muted-foreground">{label}</dt>
      <dd className="text-sm">{children}</dd>
    </div>
  );
}

/** AgentPage is the host page, keyed by the agent id: details (an offline
 *  host says since when, from its last contact), label problems and the
 *  host's jobs. Admins can rename and revoke. */
export function AgentPage() {
  const { id } = useParams({ from: '/app/agents/$id' });
  const t = useT();
  const format = useFormat();
  const { isAdmin } = useSession();
  const confirm = useConfirm();
  const toast = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [renaming, setRenaming] = useState(false);

  const agent = useQuery({ ...agentQuery(id), refetchInterval: POLL_MS });
  const jobs = useQuery({ ...jobsQuery(id), refetchInterval: POLL_MS });

  const revoke = useMutation({
    mutationFn: () => unwrap(api.DELETE('/api/v1/agents/{id}', { params: { path: { id } } })),
    onSuccess: async (_data, _vars, _ctx) => {
      toast.success(t('agents.revoked', { name: agent.data?.name ?? id }));
      await navigate({ to: '/' });
      await Promise.all(['agents', 'jobs', 'status'].map((key) => queryClient.invalidateQueries({ queryKey: [key] })));
    },
    onError: (err) => toast.error(err),
  });

  const askRevoke = async () => {
    const name = agent.data?.name ?? id;
    const ok = await confirm({ title: t('agents.revokeTitle', { name }), message: t('agents.revokeMessage'), confirmLabel: t('agents.revoke'), destructive: true });
    if (ok) revoke.mutate();
  };

  if (!agent.data) {
    return (
      <>
        <PageHeader title={t('shell.nav.agents')} />
        {agent.error ? <ErrorBanner error={agent.error} /> : <p className="text-sm text-muted-foreground">{t('common.loading')}</p>}
      </>
    );
  }

  const a = agent.data;
  const state = a.revoked ? 'revoked' : a.online ? 'online' : 'offline';
  const canManage = isAdmin && !a.revoked;
  const orphans = a.orphans ?? [];

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        title={a.name}
        actions={
          <>
            {canManage && !renaming && <Button onClick={() => setRenaming(true)}>{t('agents.rename')}</Button>}
            {canManage && (
              <Button variant="danger" busy={revoke.isPending} onClick={() => void askRevoke()}>
                {t('agents.revoke')}
              </Button>
            )}
          </>
        }
      />
      <Link to="/" className="-mt-4 text-sm text-muted-foreground hover:text-primary">
        ← {t('agents.back')}
      </Link>
      <ErrorBanner error={agent.error ?? jobs.error} />
      {renaming && canManage && <RenameForm id={a.id} name={a.name} onDone={() => setRenaming(false)} />}

      <dl className="grid gap-4 rounded-lg border border-border bg-card p-4 sm:grid-cols-2 lg:grid-cols-3">
        <Detail label={t('agents.details.id')}>
          <span className="font-mono text-xs">{a.id}</span>
        </Detail>
        <Detail label={t('agents.details.version')}>
          <span className="font-mono">{a.version}</span>
        </Detail>
        <Detail label={t('agents.details.state')}>
          {state === 'offline' && a.last_seen_at ? (
            <Badge title={formatDateTime(a.last_seen_at)}>{t('agents.offlineSince', { age: format.age(a.last_seen_at) })}</Badge>
          ) : (
            <Badge>{t(`agents.state.${state}`)}</Badge>
          )}
        </Detail>
        <Detail label={t('agents.details.lastSeen')}>
          {a.last_seen_at ? <Age date={a.last_seen_at} /> : <span className="text-muted-foreground">{t('agents.details.never')}</span>}
        </Detail>
        <Detail label={t('agents.details.timezone')}>
          {a.timezone ? <span className="font-mono">{a.timezone}</span> : <span className="text-muted-foreground">{t('agents.details.unknown')}</span>}
        </Detail>
        <Detail label={t('agents.details.enrolled')}>
          <Age date={a.created_at} />
        </Detail>
      </dl>

      {orphans.length > 0 && (
        <section className="flex flex-col gap-3">
          <div>
            <h2 className="text-base font-semibold">{t('agents.orphans.title')}</h2>
            <p className="text-sm text-muted-foreground">{t('agents.orphans.hint')}</p>
          </div>
          <Table>
            <thead>
              <tr>
                <Th>{t('agents.orphans.container')}</Th>
                <Th>{t('agents.orphans.label')}</Th>
                <Th>{t('agents.orphans.message')}</Th>
              </tr>
            </thead>
            <tbody>
              {orphans.map((o) => (
                <tr key={`${o.container}/${o.label}/${o.message}`}>
                  <Td mono>{o.container}</Td>
                  <Td mono>{o.label}</Td>
                  <Td>{o.message}</Td>
                </tr>
              ))}
            </tbody>
          </Table>
        </section>
      )}

      <section className="flex flex-col gap-3">
        <h2 className="text-base font-semibold">{t('agents.jobsTitle')}</h2>
        {jobs.data ? <JobsTable jobs={jobs.data} showHost={false} /> : <p className="text-sm text-muted-foreground">{t('common.loading')}</p>}
      </section>
    </div>
  );
}
