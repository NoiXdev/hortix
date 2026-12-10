import { Link } from '@tanstack/react-router';
import type { RefAgent, RefKind } from '../api/refs.ts';
import { refLinks } from '../api/refs.ts';

/**
 * RefList lists what an item is used by (the `used_by` of a target or
 * policy), the entries that name a page as links (see api/refs.ts); "—" for
 * none.
 */
export function RefList({ kind, refs, agents }: { kind: RefKind; refs: string[]; agents?: RefAgent[] }) {
  if (refs.length === 0) return <span className="text-muted-foreground">—</span>;
  return (
    <ul className="flex flex-col gap-0.5 font-mono text-xs">
      {refLinks(kind, refs, agents).map((ref) => (
        <li key={ref.label}>
          {ref.href ? (
            <Link to={ref.href} className="underline underline-offset-2 hover:text-primary">
              {ref.label}
            </Link>
          ) : (
            ref.label
          )}
        </li>
      ))}
    </ul>
  );
}
