import { useState } from 'react';
import { createPortal } from 'react-dom';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { LoaderCircle, RefreshCw } from 'lucide-react';
import { api, unwrap } from '../../api/client.ts';
import { isApiError } from '../../api/problem.ts';
import { useT } from '../../i18n/useT.ts';
import { Button } from '../../ui/button.tsx';
import { Dialog } from '../../ui/dialog.tsx';
import { useToast } from '../../ui/toastContext.ts';

type Outcome = { kind: 'warnings'; lines: string[] } | { kind: 'failed'; lines: string[] };

/**
 * ReloadButton (admins, in the user menu) reloads the hub's config file
 * (POST /config/reload). A clean reload is confirmed in a toast; warnings,
 * or the error lines of a refused reload (422), are listed in a dialog.
 * Any other failure goes to an error toast. After a reload every query is
 * refetched, since the catalogue may have changed.
 *
 * The dialog is portalled to <body>: the user menu's panel hides itself
 * when the user clicks elsewhere, and must not take the dialog with it.
 */
export function ReloadButton({ className }: { className?: string }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [outcome, setOutcome] = useState<Outcome | null>(null);

  const reload = useMutation({
    mutationFn: () => unwrap(api.POST('/api/v1/config/reload')),
    onSuccess: async (data) => {
      const warnings = data.warnings ?? [];
      if (warnings.length > 0) setOutcome({ kind: 'warnings', lines: warnings });
      else toast.success(t('system.reload.done'));
      await queryClient.invalidateQueries();
    },
    onError: (err) => {
      if (isApiError(err, 422) && err.errors.length > 0) setOutcome({ kind: 'failed', lines: err.errors });
      else toast.error(err);
    },
  });

  return (
    <>
      <button type="button" disabled={reload.isPending} aria-busy={reload.isPending || undefined} onClick={() => reload.mutate()} className={className}>
        {reload.isPending ? (
          <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" />
        ) : (
          <RefreshCw className="h-4 w-4" aria-hidden="true" />
        )}
        {t('system.reload.button')}
      </button>
      {outcome &&
        createPortal(
          <Dialog
            open
            onClose={() => setOutcome(null)}
            title={outcome.kind === 'warnings' ? t('system.reload.warningsTitle') : t('system.reload.failedTitle')}
            size="wide"
          >
            <div className="flex flex-col gap-4">
              <p className="text-sm">{outcome.kind === 'warnings' ? t('system.reload.warningsIntro') : t('system.reload.failedIntro')}</p>
              <ul className="flex flex-col gap-1 rounded-md border border-border bg-background px-4 py-3 font-mono text-xs">
                {outcome.lines.map((line, i) => (
                  <li key={i} className="break-words">
                    {line}
                  </li>
                ))}
              </ul>
              <div className="flex justify-end">
                <Button onClick={() => setOutcome(null)}>{t('common.close')}</Button>
              </div>
            </div>
          </Dialog>,
          document.body,
        )}
    </>
  );
}
