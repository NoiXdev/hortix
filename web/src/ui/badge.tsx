import type { ReactNode } from 'react';
import { cn } from '../lib/cn.ts';

/**
 * Badge is a neutral label next to a name: "managed by config", "default",
 * "offline", a role. `mono` for values such as a file path. Health uses
 * StatusBadge (status.tsx), never this with a colour.
 */
export function Badge({ children, mono = false, title, className }: { children: ReactNode; mono?: boolean; title?: string; className?: string }) {
  return (
    <span
      title={title}
      className={cn(
        'inline-flex items-center gap-1 rounded border border-border bg-background px-1.5 py-0.5 text-xs text-muted-foreground',
        mono && 'font-mono',
        className,
      )}
    >
      {children}
    </span>
  );
}
