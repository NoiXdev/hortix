import { useQuery } from '@tanstack/react-query';
import { archivesQuery } from '../../api/queries.ts';
import { useFormat } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import { Badge, RelativeTime } from '@noix-dev/brix-react';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { EmptyRow, Table, Td, Th } from '../../ui/table.tsx';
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
        <p key={f.target_id} className="rounded-md border border-warning/40 bg-warning/10 px-4 py-2 text-sm">
          {t('restores.archives.targetError', { target: f.target_name, error: f.error })}
        </p>
      ))}
      {archives.data ? (
        <Table label={t('restores.archives.title')}>
          <thead>
            <tr>
              <Th>{t('restores.archives.created')}</Th>
              <Th>{t('restores.archives.kind')}</Th>
              <Th>{t('restores.archives.target')}</Th>
              <Th>{t('restores.archives.size')}</Th>
              {isAdmin && <Th>{null}</Th>}
            </tr>
          </thead>
          <tbody>
            {rows.length === 0 && <EmptyRow colSpan={isAdmin ? 5 : 4}>{t('restores.archives.empty')}</EmptyRow>}
            {rows.map((a) => (
              <tr key={`${a.target_id}/${a.key}`}>
                <Td>
                  <RelativeTime datetime={a.created_at} focusable={false} className="font-mono text-sm" />
                </Td>
                <Td>
                  {a.kind === 'pre-restore' ? (
                    <Badge title={t('restores.archives.preRestoreHint')}>{t('restores.archives.preRestore')}</Badge>
                  ) : (
                    <Badge>{t('restores.archives.backup')}</Badge>
                  )}
                </Td>
                <Td>{a.target_name}</Td>
                <Td mono>{format.bytes(a.size_bytes)}</Td>
                {isAdmin && (
                  <Td>
                    <RestoreLink agent={agent} job={job} archive={a.key} target={a.target_id} preRestore={a.kind === 'pre-restore'}>
                      {t('restores.archives.restore')}
                    </RestoreLink>
                  </Td>
                )}
              </tr>
            ))}
          </tbody>
        </Table>
      ) : (
        !archives.error && <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      )}
    </section>
  );
}
