import { Link } from '@tanstack/react-router';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Badge, Button } from '@noix-dev/brix-react';
import { api, unwrap } from '../../api/client.ts';
import { jobPath } from '../../api/refs.ts';
import type { components } from '../../api/schema';
import { useT } from '../../i18n/useT.ts';
import { useToast } from '../../lib/toast.ts';

type Use = components['schemas']['CredentialUseView'];

/**
 * CredentialUses lists the jobs that name a credential and the ones an admin
 * released it to. The hub sends a credential only to an allowed job that is
 * still present, so a job that names it without a release waits for an
 * admin's "Allow"; an admin can withdraw a release with "Remove".
 */
export function CredentialUses({ id, uses, isAdmin }: { id: string; uses: Use[]; isAdmin: boolean }) {
  if (uses.length === 0) return <span className="text-muted-foreground">—</span>;
  return (
    <ul className="flex flex-col gap-1.5">
      {uses.map((u) => (
        <li key={`${u.agent_id}/${u.job}`} className="flex flex-wrap items-center gap-2">
          <Link
            to={jobPath(u.agent_id, u.job)}
            className="rounded-[3px] font-mono text-xs underline underline-offset-2 outline-none hover:text-primary focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background"
          >
            {`${u.agent}/${u.job}`}
          </Link>
          <UseBadge use={u} />
          {isAdmin && <UseAction id={id} use={u} />}
        </li>
      ))}
    </ul>
  );
}

function UseBadge({ use }: { use: Use }) {
  const t = useT();
  if (!use.allowed) return <Badge tone="warning">{t('credentials.uses.waiting')}</Badge>;
  if (!use.present) return <Badge tone="neutral">{t('credentials.uses.gone')}</Badge>;
  return <Badge tone="success">{t('credentials.uses.allowed')}</Badge>;
}

function UseAction({ id, use }: { id: string; use: Use }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const label = `${use.agent}/${use.job}`;
  const change = useMutation({
    mutationFn: () => {
      const req = { params: { path: { id } }, body: { agent_id: use.agent_id, job: use.job } };
      return unwrap(use.allowed ? api.POST('/api/v1/credentials/{id}/disallow', req) : api.POST('/api/v1/credentials/{id}/allow', req));
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['credentials'] });
      toast.success(t(use.allowed ? 'credentials.uses.removed' : 'credentials.uses.done', { id, job: label }));
    },
    onError: (err) => toast.error(err),
  });
  return (
    <Button variant={use.allowed ? 'outline' : 'default'} disabled={change.isPending} onClick={() => change.mutate()}>
      {use.allowed ? t('credentials.uses.remove') : t('credentials.uses.allow')}
    </Button>
  );
}
