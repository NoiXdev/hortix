import type { ComponentProps, ReactNode } from 'react';
import { cn } from '../lib/cn.ts';

/** Table is the bordered list every page uses (`label` is its accessible name):
 *  `<Table><thead><tr><Th>…</Th></tr></thead><tbody><tr><Td>…</Td></tr></tbody></Table>`. */
export function Table({ children, className, label }: { children: ReactNode; className?: string; label?: string }) {
  return (
    <div className={cn('overflow-x-auto rounded-lg border border-border bg-card', className)}>
      <table aria-label={label} className="w-full border-collapse text-left text-sm">{children}</table>
    </div>
  );
}

export function Th({ className, ...props }: ComponentProps<'th'>) {
  return <th scope="col" className={cn('border-b border-border px-4 py-2.5 text-xs font-semibold text-muted-foreground', className)} {...props} />;
}

/** Td; `mono` for ids, sizes, cron expressions and timestamps. */
export function Td({ className, mono = false, ...props }: ComponentProps<'td'> & { mono?: boolean }) {
  return <td className={cn('border-b border-border px-4 py-2.5 align-middle', mono && 'font-mono', className)} {...props} />;
}

/** EmptyRow fills a table that has no rows with a sentence. */
export function EmptyRow({ colSpan, children }: { colSpan: number; children: ReactNode }) {
  return (
    <tr>
      <td colSpan={colSpan} className="px-4 py-8 text-center text-sm text-muted-foreground">
        {children}
      </td>
    </tr>
  );
}
