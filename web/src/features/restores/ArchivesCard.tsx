import { useQuery } from '@tanstack/react-query';
import { archivesQuery } from '../../api/queries.ts';
import { useFormat } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import { Badge, Callout, Card, RelativeTime, Table, TableBody, TableCaption, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { RestoreLink } from './RestoreLink.tsx';

/**
 * ArchivesCard lists a job's archives on every target, newest first: when,
 * the kind (a pre-restore safety backup is marked), the target and the size.
 * A target the hub could not list is a warning line, the others still show.
 * Admins get a "Restore" link per archive. Listing asks every target, so the
 * card loads once and does not poll.
 */
export function ArchivesCard({ agent, job }: { agent: string; job: string }) {
  const t = useT();
  const format = useFormat();
  const { isAdmin } = useSession();
  const archives = useQuery(archivesQuery(agent, job));
  const rows = archives.data?.archives ?? [];
  const failed = archives.data?.target_errors ?? [];

  return (
    <section className="flex flex-col gap-3">
      <h2 className="text-base font-semibold">{t('restores.archives.title')}</h2>
      <ErrorBanner error={archives.error} />
      {failed.map((f) => (
        <Callout key={f.target_id} tone="warning">
          {t('restores.archives.targetError', { target: f.target_name, error: f.error })}
        </Callout>
      ))}
      {archives.data ? (
        <Card className="py-1">
          <Table>
            <TableCaption className="sr-only">{t('restores.archives.title')}</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead>{t('restores.archives.created')}</TableHead>
                <TableHead>{t('restores.archives.kind')}</TableHead>
                <TableHead>{t('restores.archives.target')}</TableHead>
                <TableHead>{t('restores.archives.size')}</TableHead>
                {isAdmin && <TableHead>{null}</TableHead>}
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.length === 0 && <TableEmpty colspan={isAdmin ? 5 : 4}>{t('restores.archives.empty')}</TableEmpty>}
              {rows.map((a) => (
                <TableRow key={`${a.target_id}/${a.key}`}>
                  <TableCell>
                    <RelativeTime datetime={a.created_at} focusable={false} className="font-mono text-sm" />
                  </TableCell>
                  <TableCell>
                    {a.kind === 'pre-restore' ? (
                      <Badge title={t('restores.archives.preRestoreHint')}>{t('restores.archives.preRestore')}</Badge>
                    ) : (
                      <Badge>{t('restores.archives.backup')}</Badge>
                    )}
                    {!a.verified && (
                      <Badge tone="warning" className="ml-1" title={t('restores.archives.unverifiedHint')}>
                        {t('restores.archives.unverified')}
                      </Badge>
                    )}
                  </TableCell>
                  <TableCell>{a.target_name}</TableCell>
                  <TableCell className="font-mono">{format.bytes(a.size_bytes)}</TableCell>
                  {isAdmin && (
                    <TableCell>
                      <RestoreLink agent={agent} job={job} archive={a.key} target={a.target_id} preRestore={a.kind === 'pre-restore'}>
                        {t('restores.archives.restore')}
                      </RestoreLink>
                    </TableCell>
                  )}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Card>
      ) : (
        !archives.error && <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      )}
    </section>
  );
}
