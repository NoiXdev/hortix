import { AlertTriangle } from 'lucide-react';
import { isApiError } from '../api/problem.ts';
import { useT } from '../i18n/useT.ts';
import { errorText } from './errorText.ts';

/**
 * ErrorBanner shows a failed request inline: the problem detail (or "the
 * hub cannot be reached"), and the refs of an in-use 409. Render it above
 * the data a failed refetch left in place: `<ErrorBanner error={query.error} />`.
 * Renders nothing without an error.
 */
export function ErrorBanner({ error }: { error: unknown }) {
  const t = useT();
  if (!error) return null;
  const refs = isApiError(error) ? error.refs : [];
  return (
    <div role="alert" className="flex gap-3 rounded-md border border-fail/40 bg-fail/10 px-4 py-3 text-sm text-text">
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-fail" aria-hidden="true" />
      <div className="flex flex-col gap-1">
        <p>{errorText(error, t)}</p>
        {refs.length > 0 && (
          <>
            <p className="text-muted">{t('common.errors.usedBy')}</p>
            <ul className="list-disc pl-5 font-mono text-xs">
              {refs.map((ref) => (
                <li key={ref}>{ref}</li>
              ))}
            </ul>
          </>
        )}
      </div>
    </div>
  );
}
