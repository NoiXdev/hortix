import { useState, type FormEvent } from 'react';
import { Button, Dialog, FormField, Input } from '@noix-dev/brix-react';
import type { RefAgent, RefKind } from '../api/refs.ts';
import { useT } from '../i18n/useT.ts';
import { ErrorBanner } from './error-banner.tsx';

export interface DeleteDialogProps {
  /** "Delete target offsite?" */
  title: string;
  /** The item's name (or id), typed by the user to confirm the delete. */
  name: string;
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
 * DeleteDialog asks before a delete with a typed confirmation: the delete
 * button stays disabled until the exact `name` is typed (Brix has no
 * typed-confirm dialog, so this composes Brix's Dialog, FormField and
 * Input). It keeps the refusal inside itself: an in-use 409 (the "refs
 * rule", api/refs.ts) shows why, with the referencing items as links, and
 * the dialog stays open. While the delete runs, Escape and a press outside
 * do not close it. Render it inside the route tree (a page), never from a
 * provider: the links navigate. The caller owns the mutation and closes the
 * dialog on success.
 */
export function DeleteDialog({ title, name, message, error, refs, busy, onConfirm, onClose }: DeleteDialogProps) {
  const t = useT();
  const [typed, setTyped] = useState('');
  const matches = typed === name;
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (matches && !busy) onConfirm();
  };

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
      initialFocus="first-field"
    >
      <form onSubmit={submit} className="flex flex-col gap-4">
        {message && <p className="text-sm">{message}</p>}
        <ErrorBanner error={error} refs={refs} />
        <FormField id="delete-confirm" label={t('common.typeToConfirm', { name })}>
          {(field) => <Input {...field.attrs} className="font-mono" autoComplete="off" spellCheck={false} value={typed} onValueChange={setTyped} />}
        </FormField>
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button type="submit" variant="destructive" loading={busy} disabled={!matches}>
            {t('common.delete')}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
