import { Callout } from '@noix-dev/brix-react';
import { useNavigate } from '@tanstack/react-router';
import { isApiError } from '../api/problem.ts';
import { refLinks, type RefAgent, type RefKind } from '../api/refs.ts';
import { useT } from '../i18n/useT.ts';
import { errorText } from './errorText.ts';

/**
 * ErrorBanner shows a failed request inline, as a Brix danger Callout
 * announced as an alert: the problem detail (or "the hub cannot be
 * reached"), and the refs of an in-use 409. Render it above the data a
 * failed refetch left in place: `<ErrorBanner error={query.error} />`.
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
    <Callout tone="danger" role="alert">
      <p>{errorText(error, t)}</p>
      {refs.length > 0 && (
        <>
          <p>{t('common.errors.usedBy')}</p>
          <ul className="list-disc pl-5 font-mono text-xs">
            {refs.map((ref) => (
              <li key={ref.label}>{ref.href ? <RefAnchor href={ref.href} label={ref.label} /> : ref.label}</li>
            ))}
          </ul>
        </>
      )}
    </Callout>
  );
}

// A plain anchor (the target may be a route a later page adds), navigated
// inside the SPA. The callout gives it its ink and underline.
function RefAnchor({ href, label }: { href: string; label: string }) {
  const navigate = useNavigate();
  return (
    <a
      href={href}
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
