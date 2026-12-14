import { FormField, Input } from '@noix-dev/brix-react';
import { useT } from '../../i18n/useT.ts';
import { bindText } from '../../lib/formBinding.ts';
import { SecretField } from '../../ui/secret-field.tsx';
import type { FieldsProps } from './S3Fields.tsx';

/** SFTPFields are the inputs of an SFTP target. The private key is write-only. */
export function SFTPFields({ form, error, target }: FieldsProps) {
  const t = useT();
  return (
    <>
      <div className="grid grid-cols-2 gap-4">
        <FormField id="target-host" label={t('targets.form.host')} error={error('host', 'sftp.host')}>
          {(field) => <Input {...field.attrs} className="font-mono" {...bindText(form, 'host')} />}
        </FormField>
        <FormField id="target-port" label={t('targets.form.port')} error={error('port', 'sftp.port')}>
          {(field) => <Input {...field.attrs} className="font-mono" inputMode="numeric" {...bindText(form, 'port')} />}
        </FormField>
        <FormField id="target-user" label={t('targets.form.user')} error={error('user', 'sftp.user')}>
          {(field) => <Input {...field.attrs} className="font-mono" {...bindText(form, 'user')} />}
        </FormField>
        <FormField id="target-path" label={t('targets.form.path')} hint={t('targets.form.pathHint')} error={error('path', 'sftp.path')}>
          {(field) => <Input {...field.attrs} className="font-mono" {...bindText(form, 'path')} />}
        </FormField>
      </div>
      <FormField id="target-host-key" label={t('targets.form.hostKey')} hint={t('targets.form.hostKeyHint')} error={error('host_key', 'sftp.host_key')}>
        {(field) => <Input {...field.attrs} className="font-mono" spellCheck={false} placeholder="SHA256:…" {...bindText(form, 'host_key')} />}
      </FormField>
      <SecretField
        multiline
        id="target-private-key"
        label={t('targets.form.privateKey')}
        hint={t('targets.form.privateKeyHint')}
        isSet={target?.sftp?.private_key_set ?? false}
        error={error('private_key', 'sftp.private_key')}
        {...bindText(form, 'private_key')}
      />
    </>
  );
}
