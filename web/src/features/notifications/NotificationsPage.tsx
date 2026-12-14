import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Badge, Button, Card, PageHeader, RelativeTime, Table, TableBody, TableCaption, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { channelsQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { ManagedBadge } from '../../ui/managed-badge.tsx';
import { RefList } from '../../ui/ref-list.tsx';
import { StatusBadge, type Health } from '../../ui/status.tsx';
import { ChannelActions } from './ChannelActions.tsx';
import { ChannelFormDialog } from './ChannelForm.tsx';
import { kindOf, type Channel } from './channelModel.ts';

/** where is the one-line address of a channel: the SMTP host or the webhook's
 *  scheme://host. The URL path often carries a token, so the list leaves it out. */
function where(channel: Channel): string {
  if (channel.type !== 'webhook') return channel.email?.host ?? '';
  try {
    return new URL(channel.webhook?.url ?? '').origin;
  } catch {
    return '';
  }
}

const DELIVERY_HEALTH: Record<'sent' | 'pending' | 'failed', Health> = { sent: 'ok', pending: 'warning', failed: 'failed' };

/** Delivery is the newest delivery attempt of a channel: its status, how long
 *  ago, and the (secret-free) error as the tooltip of the status. The status
 *  then takes keyboard focus and carries the error as screen-reader text. */
function Delivery({ channel }: { channel: Channel }) {
  const t = useT();
  const last = channel.last_delivery;
  if (!last) return <span className="text-muted-foreground">{t('notifications.delivery.none')}</span>;
  const badge = <StatusBadge health={DELIVERY_HEALTH[last.status]} label={t(`notifications.delivery.${last.status}`)} />;
  return (
    <div className="flex flex-wrap items-center gap-2">
      {last.error ? (
        <span title={last.error} tabIndex={0} className="cursor-help rounded-sm focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary">
          {badge}
          <span className="sr-only">{t('notifications.delivery.error', { error: last.error })}</span>
        </span>
      ) : (
        badge
      )}
      <RelativeTime datetime={last.at} className="font-mono text-sm" />
    </div>
  );
}

/** NotificationsPage lists the notification channels. Admins create, edit,
 *  duplicate, delete and send a test; config-managed ones are read-only
 *  (test and duplicate only). A viewer sees the list without controls. */
export function NotificationsPage() {
  const t = useT();
  const { isAdmin } = useSession();
  const channels = useQuery(channelsQuery);
  const [creating, setCreating] = useState(false);
  const rows = channels.data ?? [];
  const columns = isAdmin ? 7 : 6;

  return (
    <>
      <PageHeader
        title={t('shell.nav.notifications')}
        actions={isAdmin && (
          <Button variant="default" onClick={() => setCreating(true)}>
            {t('notifications.new')}
          </Button>
        )}
      />
      <div className="flex flex-col gap-4">
        <ErrorBanner error={channels.error} />
        <Card className="py-1">
          <Table loading={channels.isPending}>
            <TableCaption className="sr-only">{t('shell.nav.notifications')}</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead>{t('notifications.columns.name')}</TableHead>
                <TableHead>{t('notifications.columns.type')}</TableHead>
                <TableHead>{t('notifications.columns.language')}</TableHead>
                <TableHead>{t('notifications.columns.events')}</TableHead>
                <TableHead>{t('notifications.columns.usedBy')}</TableHead>
                <TableHead>{t('notifications.columns.lastDelivery')}</TableHead>
                {isAdmin && (
                  <TableHead>
                    <span className="sr-only">{t('common.actions')}</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {channels.isPending && <TableEmpty colspan={columns} loading loadingText={t('common.loading')} />}
              {channels.data && rows.length === 0 && <TableEmpty colspan={columns}>{t('notifications.empty')}</TableEmpty>}
              {rows.map((channel) => {
                const count = channel.events?.length ?? 0;
                return (
                  <TableRow key={channel.id}>
                    <TableCell>
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-medium">{channel.name}</span>
                        {channel.managed && !channel.config_removed && <ManagedBadge />}
                        {channel.config_removed && <ManagedBadge removed />}
                      </div>
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-col gap-0.5">
                        <Badge className="self-start">{t(`notifications.type.${kindOf(channel)}`)}</Badge>
                        <span className="font-mono text-xs text-muted-foreground">{where(channel)}</span>
                      </div>
                    </TableCell>
                    <TableCell>{t(`notifications.language.${channel.language === 'de' ? 'de' : 'en'}`)}</TableCell>
                    <TableCell>{count === 0 ? t('notifications.events.all') : t('notifications.events.count', { count })}</TableCell>
                    <TableCell>
                      <RefList kind="channel" refs={channel.used_by ?? []} />
                    </TableCell>
                    <TableCell>
                      <Delivery channel={channel} />
                    </TableCell>
                    {isAdmin && (
                      <TableCell>
                        <ChannelActions channel={channel} />
                      </TableCell>
                    )}
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </Card>
      </div>
      {creating && <ChannelFormDialog onClose={() => setCreating(false)} />}
    </>
  );
}
