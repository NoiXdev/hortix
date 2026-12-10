import type { ChangeEvent } from 'react';
import { useT } from '../../i18n/useT.ts';
import { SecretField } from '../../ui/secret-field.tsx';

/**
 * KeyField takes the age identity a restore needs when the hub does not
 * keep its private key: pasted into a masked textarea or read from an
 * uploaded file. The value belongs to the wizard's component state and
 * nowhere else; the file input is emptied once read.
 */
export function KeyField({ value, onChange, error }: { value: string; onChange: (key: string) => void; error?: string | null }) {
  const t = useT();

  async function upload(e: ChangeEvent<HTMLInputElement>) {
    const input = e.currentTarget;
    const file = input.files?.[0];
    if (!file) return;
    onChange(await file.text());
    input.value = '';
  }

  return (
    <div className="flex flex-col gap-2">
      <SecretField
        id="restore-key"
        label={t('restores.wizard.key.label')}
        hint={t('restores.wizard.key.hint')}
        isSet={false}
        multiline
        error={error}
        value={value}
        onChange={(e) => onChange(e.currentTarget.value)}
      />
      <label className="flex flex-col gap-1 text-sm">
        <span className="font-medium">{t('restores.wizard.key.upload')}</span>
        <input type="file" className="text-sm text-muted-foreground" onChange={(e) => void upload(e)} />
      </label>
    </div>
  );
}
