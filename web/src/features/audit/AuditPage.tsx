import { useInfiniteQuery } from '@tanstack/react-query';
import { Button, PageHeader, RelativeTime } from '@noix-dev/brix-react';
import { auditQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { EmptyRow, Table, Td, Th } from '../../ui/table.tsx';

/**
 * AuditPage (admins) lists the audit log, newest first, 50 entries per
 * page; "Load more" follows `next_cursor` and appends. An entry's detail is
 * collapsed JSON. Fetched on mount, no polling.
 */
export function AuditPage() {
  const t = useT();
  const audit = useInfiniteQuery(auditQuery);
  const seen = new Set<number>();
  const rows = (audit.data?.pages ?? []).flatMap((page) => page.entries ?? []).filter((e) => !seen.has(e.id) && !!seen.add(e.id));

  return (
    <>
      <PageHeader title={t('shell.nav.audit')} />
      <div className="flex flex-col gap-4">
        <ErrorBanner error={audit.error} />
        <Table label={t('shell.nav.audit')}>
          <thead>
            <tr>
              <Th>{t('audit.columns.at')}</Th>
              <Th>{t('audit.columns.actor')}</Th>
              <Th>{t('audit.columns.action')}</Th>
              <Th>{t('audit.columns.object')}</Th>
              <Th>{t('audit.columns.detail')}</Th>
            </tr>
          </thead>
          <tbody>
            {audit.isPending && <EmptyRow colSpan={5}>{t('common.loading')}</EmptyRow>}
            {audit.data && rows.length === 0 && <EmptyRow colSpan={5}>{t('audit.empty')}</EmptyRow>}
            {rows.map((e) => (
              <tr key={e.id} className="align-top">
                <Td className="whitespace-nowrap">
                  <RelativeTime datetime={e.at} focusable={false} className="font-mono text-sm" />
                </Td>
                <Td>
                  <span className="font-mono text-xs">{e.actor}</span>
                </Td>
                <Td>
                  <span className="font-mono text-xs">{e.action}</span>
                </Td>
                <Td>
                  <span className="font-mono text-xs break-all">{e.object}</span>
                </Td>
                <Td>
                  <Detail value={e.detail} />
                </Td>
              </tr>
            ))}
          </tbody>
        </Table>
        {audit.hasNextPage && (
          <div>
            <Button variant="outline" loading={audit.isFetchingNextPage} onClick={() => void audit.fetchNextPage()}>
              {t('audit.loadMore')}
            </Button>
          </div>
        )}
      </div>
    </>
  );
}

// Detail is an entry's JSON detail: one line as the summary, the indented
// JSON when opened; a dash for none.
function Detail({ value }: { value: unknown }) {
  if (value === null || value === undefined) return <span className="text-muted-foreground">—</span>;
  const line = JSON.stringify(value);
  return (
    <details className="max-w-md">
      <summary className="cursor-pointer truncate font-mono text-xs text-muted-foreground hover:text-foreground">{line}</summary>
      <pre className="mt-1 overflow-x-auto rounded bg-background p-2 font-mono text-xs">{JSON.stringify(value, null, 2)}</pre>
    </details>
  );
}
