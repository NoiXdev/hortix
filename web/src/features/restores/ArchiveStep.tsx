import type { ReactNode } from 'react';
import { formatDateTime, useFormat } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { Badge, Callout, Card, Checkbox, DescriptionList, FormField, Label, SelectField, Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { archiveId, type Archive, type Entry } from './wizardModel.ts';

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
  allowUnverified,
  onAllowUnverified,
}: {
  archives: readonly Archive[];
  archive: Archive | undefined;
  requested: string | undefined;
  notFound: boolean;
  onChoose: (id: string) => void;
  entries: readonly Entry[] | null;
  entriesLoading: boolean;
  keyField: ReactNode;
  allowUnverified: boolean;
  onAllowUnverified: (v: boolean) => void;
}) {
  const t = useT();
  const format = useFormat();

  if (archives.length === 0) return <p className="text-sm text-muted-foreground">{t('restores.wizard.archive.none')}</p>;

  return (
    <div className="flex flex-col gap-4">
      {notFound && <Callout tone="warning">{t('restores.wizard.archive.notFound', { archive: requested ?? '' })}</Callout>}
      <FormField id="restore-archive" label={t('restores.wizard.archive.label')}>
        {(field) => (
          <SelectField
            {...field.attrs}
            value={archive ? archiveId(archive) : ''}
            placeholder={t('restores.wizard.archivePlaceholder')}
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
          {!archive.verified && (
            <Callout tone="warning">
              <div className="flex flex-col gap-2">
                <p>{t('restores.wizard.archive.unverified')}</p>
                <div className="flex items-center gap-2">
                  <Checkbox id="restore-allow-unverified" value={allowUnverified} onValueChange={onAllowUnverified} />
                  <Label htmlFor="restore-allow-unverified" className="font-normal">
                    {t('restores.wizard.archive.allowUnverified')}
                  </Label>
                </div>
              </div>
            </Callout>
          )}
          <Card role="group" aria-label={t('restores.wizard.archive.chosen')}>
            <DescriptionList
              className="px-4"
              columns={3}
              items={[
                { key: 'name', label: t('restores.wizard.archive.name'), value: archive.name },
                { key: 'target', label: t('restores.wizard.archive.target'), value: archive.target_name },
                { key: 'size', label: t('restores.wizard.archive.size'), value: format.bytes(archive.size_bytes) },
                { key: 'kind', label: t('restores.wizard.archive.kind') },
                { key: 'created', label: t('restores.wizard.archive.created'), value: formatDateTime(archive.created_at) },
              ]}
              value={(item) =>
                item.key === 'kind' ? (
                  <Badge>{t(archive.kind === 'pre-restore' ? 'restores.archives.preRestore' : 'restores.archives.backup')}</Badge>
                ) : item.key === 'name' ? (
                  <span className="break-all font-mono">{archive.name}</span>
                ) : undefined
              }
            />
          </Card>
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
