import { useState, type FormEvent } from 'react';
import { fieldIssues } from '../api/fieldErrors.ts';
import { useT } from '../i18n/useT.ts';
import { Button } from '@noix-dev/brix-react';
import { Dialog } from './dialog.tsx';
import { errorText } from './errorText.ts';
import { Field, Input } from './field.tsx';

/**
 * DuplicateDialog asks for the new name of a copy (targets, policies,
 * credentials). A refused name (taken, empty) shows next to the field and the
 * input stays. The caller owns the mutation and closes the dialog on success.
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
    <Dialog open onClose={onClose} title={title} dismissible={!busy}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <Field id="duplicate-name" label={t('common.newName')} error={error ? (fieldIssues(error, ['name']).fields.name ?? errorText(error, t)) : null}>
          <Input id="duplicate-name" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
        </Field>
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
