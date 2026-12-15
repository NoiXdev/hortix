import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { Badge, Button, Card, PageHeader, RelativeTime, Table, TableBody, TableCaption, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { agentsQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { cn } from '../../lib/cn.ts';
import { useSession } from '../../lib/session.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { EnrollDialog } from './EnrollDialog.tsx';
import { TokensCard } from './TokensCard.tsx';

/** AgentsPage lists every enrolled host, revoked ones included, each linked
 *  to its host page. Admins add a host through an enrollment token and see
 *  and revoke the tokens. */
export function AgentsPage() {
  const t = useT();
  const { isAdmin } = useSession();
  const agents = useQuery(agentsQuery);
  const [enrolling, setEnrolling] = useState(false);
  const queryClient = useQueryClient();
  const closeEnroll = () => {
    setEnrolling(false);
    void queryClient.invalidateQueries({ queryKey: ['agents'] });
  };
  const rows = agents.data ?? [];

  return (
    <>
      <PageHeader
        title={t('shell.nav.agents')}
        actions={isAdmin && (
          <Button variant="default" onClick={() => setEnrolling(true)}>
            {t('agents.add')}
          </Button>
        )}
      />
      <div className="flex flex-col gap-4">
        <ErrorBanner error={agents.error} />
        <Card className="py-1">
          <Table loading={agents.isPending}>
            <TableCaption className="sr-only">{t('shell.nav.agents')}</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead>{t('agents.columns.name')}</TableHead>
                <TableHead>{t('agents.columns.id')}</TableHead>
                <TableHead>{t('agents.columns.version')}</TableHead>
                <TableHead>{t('agents.columns.state')}</TableHead>
                <TableHead>{t('agents.columns.lastSeen')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {agents.isPending && <TableEmpty colspan={5} loading loadingText={t('common.loading')} />}
              {agents.data && rows.length === 0 && <TableEmpty colspan={5}>{t('agents.empty')}</TableEmpty>}
              {rows.map((a) => {
                const state = a.revoked ? 'revoked' : a.online ? 'online' : 'offline';
                return (
                  <TableRow key={a.id} className={cn(a.revoked && 'text-muted-foreground')}>
                    <TableCell>
                      <Link to="/agents/$id" params={{ id: a.id }} className="font-medium hover:text-primary">
                        {a.name}
                      </Link>
                    </TableCell>
                    <TableCell>
                      <span className="font-mono text-xs">{a.id}</span>
                    </TableCell>
                    <TableCell>
                      {a.version ? <span className="font-mono">{a.version}</span> : <span className="text-muted-foreground">—</span>}
                    </TableCell>
                    <TableCell>
                      <Badge>{t(`agents.state.${state}`)}</Badge>
                    </TableCell>
                    <TableCell>{a.last_seen_at ? <RelativeTime datetime={a.last_seen_at} focusable={false} className="font-mono text-sm" /> : <span className="text-muted-foreground">{t('agents.details.never')}</span>}</TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </Card>
        {isAdmin && <TokensCard />}
      </div>
      {enrolling && <EnrollDialog onClose={closeEnroll} />}
    </>
  );
}
