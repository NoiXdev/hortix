import type { UseFormRegister } from 'react-hook-form';
import { useT } from '../../i18n/useT.ts';
import { Field, Input, Select, Textarea } from '../../ui/field.tsx';
import { SecretField } from '../../ui/secret-field.tsx';
import type { Channel, Security, Values } from './channelModel.ts';

export interface FieldsProps {
  register: UseFormRegister<Values>;
  /** The message of a field: the client-side rule first, then the hub's. */
  error: (field: keyof Values, key?: string) => string | null;
  channel?: Channel;
}

/** EmailFields are the inputs of an e-mail channel. The password is write-only. */
export function EmailFields({ register, error, channel, security }: FieldsProps & { security: Security }) {
  const t = useT();
  return (
    <>
      <div className="grid grid-cols-2 gap-4">
        <Field id="channel-host" label={t('notifications.form.host')} error={error('host', 'email.host')}>
          <Input id="channel-host" mono {...register('host')} />
        </Field>
        <Field id="channel-port" label={t('notifications.form.port')} hint={t('notifications.form.portHint')} error={error('port', 'email.port')}>
          <Input id="channel-port" mono inputMode="numeric" {...register('port')} />
        </Field>
        <Field
          id="channel-security"
          label={t('notifications.form.security')}
          hint={security === 'none' ? t('notifications.form.securityNoneWarning') : undefined}
          error={error('security', 'email.security')}
        >
          <Select id="channel-security" {...register('security')}>
            <option value="starttls">{t('notifications.form.securityStarttls')}</option>
            <option value="tls">{t('notifications.form.securityTls')}</option>
            <option value="none">{t('notifications.form.securityNone')}</option>
          </Select>
        </Field>
        <Field id="channel-from" label={t('notifications.form.from')} error={error('from', 'email.from')}>
          <Input id="channel-from" mono {...register('from')} />
        </Field>
        <Field id="channel-username" label={t('notifications.form.username')} hint={t('notifications.form.usernameHint')} error={error('username', 'email.username')}>
          <Input id="channel-username" mono autoComplete="off" {...register('username')} />
        </Field>
        <SecretField
          id="channel-password"
          label={t('notifications.form.password')}
          isSet={channel?.email?.password_set ?? false}
          error={error('password', 'email.password')}
          {...register('password')}
        />
      </div>
      <Field id="channel-to" label={t('notifications.form.to')} hint={t('notifications.form.toHint')} error={error('to', 'email.to')}>
        <Textarea id="channel-to" mono spellCheck={false} {...register('to')} />
      </Field>
    </>
  );
}

/** WebhookFields are the inputs of a webhook channel. The signing secret is
 *  write-only and, once set, can only be replaced. */
export function WebhookFields({ register, error, channel }: FieldsProps) {
  const t = useT();
  return (
    <>
      <Field id="channel-url" label={t('notifications.form.url')} hint={t('notifications.form.urlHint')} error={error('url', 'webhook.url')}>
        <Input id="channel-url" mono spellCheck={false} placeholder="https://" {...register('url')} />
      </Field>
      <SecretField
        id="channel-signing-secret"
        label={t('notifications.form.signingSecret')}
        hint={t('notifications.form.signingSecretHint')}
        isSet={channel?.webhook?.signing_secret_set ?? false}
        error={error('signing_secret', 'webhook.signing_secret')}
        {...register('signing_secret')}
      />
    </>
  );
}
