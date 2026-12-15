import { useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate, useParams } from '@tanstack/react-router';
import {
  Badge,
  Button,
  Card,
  DescriptionList,
  PageHeader,
  RelativeTime,
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@noix-dev/brix-react';
import { api, unwrap } from '../../api/client.ts';
import { agentQuery, jobsQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { POLL_MS } from '../../lib/queryClient.ts';
import { useSession } from '../../lib/session.ts';
import { useConfirm } from '../../lib/confirm.tsx';
import { useRouteNavigate } from '../../lib/routeNavigate.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { useToast } from '../../lib/toast.ts';
import { JobsTable } from '../jobs/JobsTable.tsx';
import { EncryptionKeysCard } from './EncryptionKeysCard.tsx';
import { RenameForm } from './RenameForm.tsx';

/** AgentPage is the host page, keyed by the agent id: details (an offline
 *  host says since when, from its last contact), label problems and the
 *  host's jobs. Admins can rename and revoke. */
export function AgentPage() {
  const { id } = useParams({ from: '/app/agents/$id' });
  const t = useT();
  const { isAdmin } = useSession();
  const confirm = useConfirm();
  const toast = useToast();
  const navigate = useNavigate();
  const onNavigate = useRouteNavigate();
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
        <PageHeader title={t('shell.nav.agents')} backTo="/" backLabel={t('agents.back')} onNavigate={onNavigate} />
        {agent.error ? <ErrorBanner error={agent.error} /> : <p className="text-sm text-muted-foreground">{t('common.loading')}</p>}
      </>
    );
  }

  const a = agent.data;
  const state = a.revoked ? 'revoked' : a.online ? 'online' : 'offline';
  const canManage = isAdmin && !a.revoked;
  const orphans = a.orphans ?? [];

  // The facts as text where they are text; the rest drawn by the list's
  // `value` render prop, by key.
  const drawn: Record<string, ReactNode> = {
    state:
      state === 'offline' && a.last_seen_at ? (
        <Badge>
          {t('agents.offlineSince')} <RelativeTime datetime={a.last_seen_at} />
        </Badge>
      ) : (
        <Badge>{t(`agents.state.${state}`)}</Badge>
      ),
    version: a.version ? <span className="font-mono">{a.version}</span> : undefined,
    timezone: a.timezone ? <span className="font-mono">{a.timezone}</span> : undefined,
    lastSeen: a.last_seen_at ? <RelativeTime datetime={a.last_seen_at} className="font-mono text-sm" /> : undefined,
    enrolled: <RelativeTime datetime={a.created_at} className="font-mono text-sm" />,
  };

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        title={a.name}
        backTo="/"
        backLabel={t('agents.back')}
        onNavigate={onNavigate}
        actions={
          <>
            {canManage && !renaming && <Button variant="outline" onClick={() => setRenaming(true)}>{t('agents.rename')}</Button>}
            {canManage && (
              <Button variant="destructive" loading={revoke.isPending} onClick={() => void askRevoke()}>
                {t('agents.revoke')}
              </Button>
            )}
          </>
        }
      />
      <ErrorBanner error={agent.error ?? jobs.error} />
      {renaming && canManage && <RenameForm id={a.id} name={a.name} onDone={() => setRenaming(false)} />}

      <Card>
        <DescriptionList
          className="px-4"
          columns={3}
          items={[
            { key: 'id', label: t('agents.details.id'), value: a.id, copy: true },
            { key: 'version', label: t('agents.details.version'), value: a.version },
            { key: 'state', label: t('agents.details.state') },
            { key: 'lastSeen', label: t('agents.details.lastSeen'), value: t('agents.details.never') },
            { key: 'timezone', label: t('agents.details.timezone'), value: a.timezone || t('agents.details.unknown') },
            { key: 'enrolled', label: t('agents.details.enrolled') },
          ]}
          value={(item) => drawn[item.key ?? '']}
        />
      </Card>

      <EncryptionKeysCard id={a.id} encryption={a.encryption} canEdit={canManage} />

      {orphans.length > 0 && (
        <section className="flex flex-col gap-3">
          <div>
            <h2 className="text-base font-semibold">{t('agents.orphans.title')}</h2>
            <p className="text-sm text-muted-foreground">{t('agents.orphans.hint')}</p>
          </div>
          <Card className="py-1">
            <Table>
              <TableCaption className="sr-only">{t('agents.orphans.title')}</TableCaption>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('agents.orphans.container')}</TableHead>
                  <TableHead>{t('agents.orphans.label')}</TableHead>
                  <TableHead>{t('agents.orphans.message')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {orphans.map((o) => (
                  <TableRow key={`${o.container}/${o.label}/${o.message}`}>
                    <TableCell className="font-mono">{o.container}</TableCell>
                    <TableCell className="font-mono">{o.label}</TableCell>
                    <TableCell className="whitespace-normal">{o.message}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </Card>
        </section>
      )}

      <section className="flex flex-col gap-3">
        <h2 className="text-base font-semibold">{t('agents.jobsTitle')}</h2>
        {jobs.data ? <JobsTable jobs={jobs.data} showHost={false} /> : <p className="text-sm text-muted-foreground">{t('common.loading')}</p>}
      </section>
    </div>
  );
}
