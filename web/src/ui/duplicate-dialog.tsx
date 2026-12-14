import { useState, type FormEvent } from 'react';
import { fieldIssues } from '../api/fieldErrors.ts';
import { useT } from '../i18n/useT.ts';
import { Button, Dialog, FormField, Input } from '@noix-dev/brix-react';
import { errorText } from './errorText.ts';

/**
 * DuplicateDialog asks for the new name of a copy (targets, policies,
 * credentials). A refused name (taken, empty) shows next to the field and the
 * input stays. While the copy is made, Escape and a press outside do not
 * close it. The caller owns the mutation and closes the dialog on success.
 */
export function DuplicateDialog({
  title,
  error,
  busy,
  onSubmit,
  onClose,
}: {
  title: string;
  error: unknown;
  busy: boolean;
  onSubmit: (name: string) => void;
  onClose: () => void;
}) {
  const t = useT();
  const [name, setName] = useState('');
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (name.trim()) onSubmit(name.trim());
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
        <FormField id="duplicate-name" label={t('common.newName')} error={error ? (fieldIssues(error, ['name']).fields.name ?? errorText(error, t)) : undefined}>
          {(field) => <Input {...field.attrs} value={name} onValueChange={setName} />}
        </FormField>
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" variant="default" loading={busy} disabled={!name.trim()}>
            {t('common.duplicate')}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
