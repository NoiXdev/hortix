import { AlertTriangle } from 'lucide-react';
import { useNavigate } from '@tanstack/react-router';
import { isApiError } from '../api/problem.ts';
import { refLinks, type RefAgent, type RefKind } from '../api/refs.ts';
import { useT } from '../i18n/useT.ts';
import { errorText } from './errorText.ts';

/**
 * ErrorBanner shows a failed request inline: the problem detail (or "the
 * hub cannot be reached"), and the refs of an in-use 409. Render it above
 * the data a failed refetch left in place: `<ErrorBanner error={query.error} />`.
 * Renders nothing without an error.
 *
 * In-use 409s belong here, not in a toast (see api/refs.ts): pass
 * `refs={{ kind: 'target' | 'policy' | 'credential', agents }}` and the
 * refs that name a page become links. Without it they are plain text.
 */
export function ErrorBanner({ error, refs: context }: { error: unknown; refs?: { kind: RefKind; agents?: RefAgent[] } }) {
  const t = useT();
  if (!error) return null;
  const refs = isApiError(error) ? refLinks(context?.kind, error.refs, context?.agents) : [];
  return (
    <div role="alert" className="flex gap-3 rounded-md border border-destructive/40 bg-destructive/10 px-4 py-3 text-sm text-foreground">
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-destructive" aria-hidden="true" />
      <div className="flex flex-col gap-1">
        <p>{errorText(error, t)}</p>
        {refs.length > 0 && (
          <>
            <p className="text-muted-foreground">{t('common.errors.usedBy')}</p>
            <ul className="list-disc pl-5 font-mono text-xs">
              {refs.map((ref) => (
                <li key={ref.label}>{ref.href ? <RefAnchor href={ref.href} label={ref.label} /> : ref.label}</li>
              ))}
            </ul>
          </>
        )}
      </div>
    </div>
  );
}

// A plain anchor (the target may be a route a later page adds), navigated
// inside the SPA.
function RefAnchor({ href, label }: { href: string; label: string }) {
  const navigate = useNavigate();
  return (
    <a
      href={href}
      className="text-foreground underline underline-offset-2 hover:text-primary"
      onClick={(e) => {
        if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        void navigate({ href });
      }}
    >
      {label}
    </a>
  );
}
