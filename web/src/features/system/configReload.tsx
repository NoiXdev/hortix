import { useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import { isApiError } from '../../api/problem.ts';
import { useT } from '../../i18n/useT.ts';
import { Button } from '@noix-dev/brix-react';
import { Dialog } from '../../ui/dialog.tsx';
import { useToast } from '../../lib/toast.ts';

type Outcome = { kind: 'warnings'; lines: string[] } | { kind: 'failed'; lines: string[] };

/** What useConfigReload gives its caller. */
export interface ConfigReload {
  /** Starts a reload; ignored while one is running. */
  reload: () => void;
  pending: boolean;
  /** The outcome dialog (warnings, or the error lines of a refused reload); render it. */
  dialog: ReactNode;
}

/**
 * useConfigReload (admins, from the user menu) reloads the hub's config
 * file (POST /config/reload). A clean reload is confirmed in a toast;
 * warnings, or the error lines of a refused reload (422), are listed in a
 * dialog. Any other failure goes to an error toast. After a reload every
 * query is refetched, since the catalogue may have changed.
 *
 * The dialog is portalled to <body>: the user menu closes as the reload
 * is chosen, and must not take the dialog with it.
 */
export function useConfigReload(): ConfigReload {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [outcome, setOutcome] = useState<Outcome | null>(null);

  const mutation = useMutation({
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

  const dialog =
    outcome &&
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
            <Button variant="outline" onClick={() => setOutcome(null)}>{t('common.close')}</Button>
          </div>
        </div>
      </Dialog>,
      document.body,
    );

  return {
    reload: () => {
      if (!mutation.isPending) mutation.mutate();
    },
    pending: mutation.isPending,
    dialog,
  };
}
