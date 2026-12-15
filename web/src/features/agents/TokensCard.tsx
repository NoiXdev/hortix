import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Badge, Button, Card, Table, TableBody, TableCaption, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { api, unwrap } from '../../api/client.ts';
import type { components } from '../../api/schema';
import { agentsQuery, tokensQuery } from '../../api/queries.ts';
import { formatDateTime } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { cn } from '../../lib/cn.ts';
import { useConfirm } from '../../lib/confirm.tsx';
import { useToast } from '../../lib/toast.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';

type Token = components['schemas']['TokenView'];
type TokenState = 'active' | 'revoked' | 'expired' | 'usedUp';

/** tokenState is what a token can still do: revoked, expired and used up
 *  tokens enroll nothing. */
function tokenState(tok: Token, now: number): TokenState {
  if (tok.revoked_at) return 'revoked';
  if (Date.parse(tok.expires_at) <= now) return 'expired';
  if (tok.uses >= tok.max_uses) return 'usedUp';
  return 'active';
}

/**
 * TokensCard lists the enrollment tokens for an admin, with their uses and
 * the hosts they enrolled, and revokes a token that can still enroll.
 * Revoking a host revokes its token too, on the hub.
 */
export function TokensCard() {
  const t = useT();
  const confirm = useConfirm();
  const toast = useToast();
  const queryClient = useQueryClient();
  const tokens = useQuery(tokensQuery);
  const agents = useQuery(agentsQuery);
  const names = new Map((agents.data ?? []).map((a) => [a.id, a.name]));
  const rows = tokens.data ?? [];
  // Expiry is judged against when the page opened; the list refetches on
  // every change.
  const [now] = useState(() => Date.now());

  const revoke = useMutation({
    mutationFn: (id: string) => unwrap(api.DELETE('/api/v1/agents/tokens/{id}', { params: { path: { id } } })),
    onSuccess: async () => {
      toast.success(t('agents.tokens.revoked'));
      await queryClient.invalidateQueries({ queryKey: tokensQuery.queryKey });
    },
    onError: (err) => toast.error(err),
  });
  const askRevoke = async (id: string) => {
    const ok = await confirm({
      title: t('agents.tokens.revokeTitle'),
      message: t('agents.tokens.revokeMessage'),
      confirmLabel: t('agents.tokens.revoke'),
      destructive: true,
    });
    if (ok) revoke.mutate(id);
  };

  return (
    <section className="flex flex-col gap-2">
      <h2 className="text-base font-semibold">{t('agents.tokens.title')}</h2>
      <p className="text-sm text-muted-foreground">{t('agents.tokens.hint')}</p>
      <ErrorBanner error={tokens.error} />
      <Card className="py-1">
        <Table loading={tokens.isPending}>
          <TableCaption className="sr-only">{t('agents.tokens.title')}</TableCaption>
          <TableHeader>
            <TableRow>
              <TableHead>{t('agents.tokens.created')}</TableHead>
              <TableHead>{t('agents.tokens.createdBy')}</TableHead>
              <TableHead>{t('agents.tokens.uses')}</TableHead>
              <TableHead>{t('agents.tokens.expires')}</TableHead>
              <TableHead>{t('agents.tokens.state')}</TableHead>
              <TableHead>{t('agents.tokens.hosts')}</TableHead>
              <TableHead>{null}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {tokens.isPending && <TableEmpty colspan={7} loading loadingText={t('common.loading')} />}
            {tokens.data && rows.length === 0 && <TableEmpty colspan={7}>{t('agents.tokens.empty')}</TableEmpty>}
            {rows.map((tok) => {
              const state = tokenState(tok, now);
              return (
                <TableRow key={tok.id} className={cn(state !== 'active' && 'text-muted-foreground')}>
                  <TableCell className="font-mono text-sm">{formatDateTime(tok.created_at)}</TableCell>
                  <TableCell>{tok.created_by}</TableCell>
                  <TableCell className="font-mono">{t('agents.tokens.usesValue', { uses: String(tok.uses), max: String(tok.max_uses) })}</TableCell>
                  <TableCell className="font-mono text-sm">{formatDateTime(tok.expires_at)}</TableCell>
                  <TableCell>
                    <Badge tone={state === 'active' ? 'success' : undefined}>{t(`agents.tokens.states.${state}`)}</Badge>
                  </TableCell>
                  <TableCell>{(tok.agents ?? []).map((id) => names.get(id) ?? id).join(', ') || '—'}</TableCell>
                  <TableCell className="text-right">
                    {state === 'active' && (
                      <Button variant="destructive" size="sm" loading={revoke.isPending && revoke.variables === tok.id} onClick={() => void askRevoke(tok.id)}>
                        {t('agents.tokens.revoke')}
                      </Button>
                    )}
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      </Card>
    </section>
  );
}
