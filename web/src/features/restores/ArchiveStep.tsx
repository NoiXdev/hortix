import type { ReactNode } from 'react';
import { formatDateTime, useFormat } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { Badge, Card, FormField, SelectField, Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { archiveId, type Archive, type Entry } from './wizardModel.ts';

function Detail({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="text-xs font-semibold text-muted-foreground">{label}</dt>
      <dd className="text-sm">{children}</dd>
    </div>
  );
}

/** EntriesTable lists an archive's entries: service, kind, path and size. */
function EntriesTable({ entries }: { entries: readonly Entry[] }) {
  const t = useT();
  const format = useFormat();
  return (
    <Card className="py-1">
      <Table>
        <TableCaption className="sr-only">{t('restores.wizard.archive.contents')}</TableCaption>
        <TableHeader>
          <TableRow>
            <TableHead>{t('restores.wizard.archive.service')}</TableHead>
            <TableHead>{t('restores.wizard.archive.entryKind')}</TableHead>
            <TableHead>{t('restores.wizard.archive.path')}</TableHead>
            <TableHead>{t('restores.wizard.archive.size')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {entries.map((e) => (
            <TableRow key={e.path}>
              <TableCell>{e.service}</TableCell>
              <TableCell>{t(`restores.wizard.entryKind.${e.kind}`)}</TableCell>
              <TableCell className="font-mono break-all whitespace-normal">
                {e.path}
              </TableCell>
              <TableCell className="font-mono">{format.bytes(e.size)}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </Card>
  );
}

/**
 * ArchiveStep is the first step: which archive to restore from (a picker
 * over the job's listing, opened on the one the link named), its name,
 * target, size and kind, and its contents. The contents come from the
 * run's manifest or, once planned, from the host; without a manifest the
 * hub knows none and the target host reads them, for which `keyField`
 * (given when the hub does not keep its key) asks for the key.
 */
export function ArchiveStep({
  archives,
  archive,
  requested,
  notFound,
  onChoose,
  entries,
  entriesLoading,
  keyField,
}: {
  archives: readonly Archive[];
  archive: Archive | undefined;
  requested: string | undefined;
  notFound: boolean;
  onChoose: (id: string) => void;
  entries: readonly Entry[] | null;
  entriesLoading: boolean;
  keyField: ReactNode;
}) {
  const t = useT();
  const format = useFormat();

  if (archives.length === 0) return <p className="text-sm text-muted-foreground">{t('restores.wizard.archive.none')}</p>;

  return (
    <div className="flex flex-col gap-4">
      {notFound && (
        <p className="rounded-md border border-warning/40 bg-warning/10 px-4 py-2 text-sm">{t('restores.wizard.archive.notFound', { archive: requested ?? '' })}</p>
      )}
      <FormField id="restore-archive" label={t('restores.wizard.archive.label')}>
        {(field) => (
          <SelectField
            {...field.attrs}
            value={archive ? archiveId(archive) : ''}
            onValueChange={onChoose}
            options={archives.map((a) => ({
              value: archiveId(a),
              label: t('restores.wizard.archive.option', { created: formatDateTime(a.created_at), name: a.name, target: a.target_name }),
            }))}
          />
        )}
      </FormField>
      {archive && (
        <>
          <dl role="group" aria-label={t('restores.wizard.archive.chosen')} className="grid grid-cols-1 gap-4 rounded-lg border border-border bg-card p-4 sm:grid-cols-2 lg:grid-cols-3">
            <Detail label={t('restores.wizard.archive.name')}>
              <span className="break-all font-mono">{archive.name}</span>
            </Detail>
            <Detail label={t('restores.wizard.archive.target')}>{archive.target_name}</Detail>
            <Detail label={t('restores.wizard.archive.size')}>{format.bytes(archive.size_bytes)}</Detail>
            <Detail label={t('restores.wizard.archive.kind')}>
              <Badge>{t(archive.kind === 'pre-restore' ? 'restores.archives.preRestore' : 'restores.archives.backup')}</Badge>
            </Detail>
            <Detail label={t('restores.wizard.archive.created')}>{formatDateTime(archive.created_at)}</Detail>
          </dl>
          <section className="flex flex-col gap-2">
            <h2 className="text-base font-semibold">{t('restores.wizard.archive.contents')}</h2>
            {entries ? (
              <EntriesTable entries={entries} />
            ) : (
              <p className="text-sm text-muted-foreground">
                {!archive.has_manifest
                  ? t('restores.wizard.archive.unknownContents')
                  : entriesLoading
                    ? t('restores.wizard.archive.loadingContents')
                    : t('restores.wizard.archive.contentsLater')}
              </p>
            )}
          </section>
          {keyField}
        </>
      )}
    </div>
  );
}
