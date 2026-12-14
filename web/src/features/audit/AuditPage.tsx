import { useInfiniteQuery } from '@tanstack/react-query';
import { Button, Card, PageHeader, RelativeTime, Table, TableBody, TableCaption, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from '@noix-dev/brix-react';
import { auditQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';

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
        <Card className="py-1">
          <Table loading={audit.isPending}>
            <TableCaption className="sr-only">{t('shell.nav.audit')}</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead>{t('audit.columns.at')}</TableHead>
                <TableHead>{t('audit.columns.actor')}</TableHead>
                <TableHead>{t('audit.columns.action')}</TableHead>
                <TableHead>{t('audit.columns.object')}</TableHead>
                <TableHead>{t('audit.columns.detail')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {audit.isPending && <TableEmpty colspan={5} loading loadingText={t('common.loading')} />}
              {audit.data && rows.length === 0 && <TableEmpty colspan={5}>{t('audit.empty')}</TableEmpty>}
              {rows.map((e) => (
                <TableRow key={e.id} className="align-top">
                  <TableCell>
                    <RelativeTime datetime={e.at} focusable={false} className="font-mono text-sm" />
                  </TableCell>
                  <TableCell>
                    <span className="font-mono text-xs">{e.actor}</span>
                  </TableCell>
                  <TableCell>
                    <span className="font-mono text-xs">{e.action}</span>
                  </TableCell>
                  <TableCell className="whitespace-normal">
                    <span className="font-mono text-xs break-all">{e.object}</span>
                  </TableCell>
                  <TableCell className="whitespace-normal">
                    <Detail value={e.detail} />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Card>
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
