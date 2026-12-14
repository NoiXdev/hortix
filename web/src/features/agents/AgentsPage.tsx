import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { PageHeader } from '@noix-dev/brix-react';
import { agentsQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { cn } from '../../lib/cn.ts';
import { useSession } from '../../lib/session.ts';
import { Age } from '../../ui/age.tsx';
import { Badge } from '../../ui/badge.tsx';
import { Button } from '../../ui/button.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { EmptyRow, Table, Td, Th } from '../../ui/table.tsx';
import { EnrollDialog } from './EnrollDialog.tsx';

/** AgentsPage lists every enrolled host, revoked ones included, each linked
 *  to its host page. Admins add a host through an enrollment token. */
export function AgentsPage() {
  const t = useT();
  const { isAdmin } = useSession();
  const agents = useQuery(agentsQuery);
  const [enrolling, setEnrolling] = useState(false);
  const rows = agents.data ?? [];

  return (
    <>
      <PageHeader
        title={t('shell.nav.agents')}
        actions={isAdmin && (
          <Button variant="primary" onClick={() => setEnrolling(true)}>
            {t('agents.add')}
          </Button>
        )}
      />
      <div className="flex flex-col gap-4">
        <ErrorBanner error={agents.error} />
        <Table label={t('shell.nav.agents')}>
          <thead>
            <tr>
              <Th>{t('agents.columns.name')}</Th>
              <Th>{t('agents.columns.id')}</Th>
              <Th>{t('agents.columns.version')}</Th>
              <Th>{t('agents.columns.state')}</Th>
              <Th>{t('agents.columns.lastSeen')}</Th>
            </tr>
          </thead>
          <tbody>
            {agents.isPending && <EmptyRow colSpan={5}>{t('common.loading')}</EmptyRow>}
            {agents.data && rows.length === 0 && <EmptyRow colSpan={5}>{t('agents.empty')}</EmptyRow>}
            {rows.map((a) => {
              const state = a.revoked ? 'revoked' : a.online ? 'online' : 'offline';
              return (
                <tr key={a.id} className={cn(a.revoked && 'text-muted-foreground')}>
                  <Td>
                    <Link to="/agents/$id" params={{ id: a.id }} className="font-medium hover:text-primary">
                      {a.name}
                    </Link>
                  </Td>
                  <Td>
                    <span className="font-mono text-xs">{a.id}</span>
                  </Td>
                  <Td>
                    {a.version ? <span className="font-mono">{a.version}</span> : <span className="text-muted-foreground">—</span>}
                  </Td>
                  <Td>
                    <Badge>{t(`agents.state.${state}`)}</Badge>
                  </Td>
                  <Td>{a.last_seen_at ? <Age date={a.last_seen_at} /> : <span className="text-muted-foreground">{t('agents.details.never')}</span>}</Td>
                </tr>
              );
            })}
          </tbody>
        </Table>
      </div>
      {enrolling && <EnrollDialog onClose={() => setEnrolling(false)} />}
    </>
  );
}
