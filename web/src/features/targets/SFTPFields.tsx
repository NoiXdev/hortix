import { useT } from '../../i18n/useT.ts';
import { Field, Input } from '../../ui/field.tsx';
import { SecretField } from '../../ui/secret-field.tsx';
import type { FieldsProps } from './S3Fields.tsx';

/** SFTPFields are the inputs of an SFTP target. The private key is write-only. */
export function SFTPFields({ register, error, target }: FieldsProps) {
  const t = useT();
  return (
    <>
      <div className="grid grid-cols-2 gap-4">
        <Field id="target-host" label={t('targets.form.host')} error={error('host', 'sftp.host')}>
          <Input id="target-host" mono {...register('host')} />
        </Field>
        <Field id="target-port" label={t('targets.form.port')} error={error('port', 'sftp.port')}>
          <Input id="target-port" mono inputMode="numeric" {...register('port')} />
        </Field>
        <Field id="target-user" label={t('targets.form.user')} error={error('user', 'sftp.user')}>
          <Input id="target-user" mono {...register('user')} />
        </Field>
        <Field id="target-path" label={t('targets.form.path')} hint={t('targets.form.pathHint')} error={error('path', 'sftp.path')}>
          <Input id="target-path" mono {...register('path')} />
        </Field>
      </div>
      <Field id="target-host-key" label={t('targets.form.hostKey')} hint={t('targets.form.hostKeyHint')} error={error('host_key', 'sftp.host_key')}>
        <Input id="target-host-key" mono spellCheck={false} placeholder="SHA256:…" {...register('host_key')} />
      </Field>
      <SecretField
        multiline
        id="target-private-key"
        label={t('targets.form.privateKey')}
        hint={t('targets.form.privateKeyHint')}
        isSet={target?.sftp?.private_key_set ?? false}
        error={error('private_key', 'sftp.private_key')}
        {...register('private_key')}
      />
    </>
  );
}
