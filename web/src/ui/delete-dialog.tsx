import { Button, Dialog } from '@noix-dev/brix-react';
import type { RefAgent, RefKind } from '../api/refs.ts';
import { useT } from '../i18n/useT.ts';
import { ErrorBanner } from './error-banner.tsx';

export interface DeleteDialogProps {
  /** "Delete target offsite?" */
  title: string;
  message?: string;
  /** The error of the delete request; an in-use 409 lists its refs as links. */
  error: unknown;
  /** How to link the refs of an in-use 409; without it, any refs stay text. */
  refs?: { kind: RefKind; agents?: RefAgent[] };
  busy: boolean;
  onConfirm: () => void;
  onClose: () => void;
}

/**
 * DeleteDialog asks before a delete and keeps the refusal inside itself: an
 * in-use 409 (the "refs rule", api/refs.ts) shows why, with the referencing
 * items as links (ErrorBanner inside a Brix Dialog), and the dialog stays
 * open. While the delete runs, Escape and a press outside do not close it,
 * and there is no close cross. Render it inside the route tree (a page),
 * never from a provider: the links navigate. The caller owns the mutation
 * and closes the dialog on success.
 */
export function DeleteDialog({ title, message, error, refs, busy, onConfirm, onClose }: DeleteDialogProps) {
  const t = useT();
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={title}
      size="md"
      persistent={busy}
      hideClose={busy}
    >
      <div className="flex flex-col gap-4">
        {message && <p className="text-sm">{message}</p>}
        <ErrorBanner error={error} refs={refs} />
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button variant="destructive" loading={busy} onClick={onConfirm}>
            {t('common.delete')}
          </Button>
        </div>
      </div>
    </Dialog>
  );
}
