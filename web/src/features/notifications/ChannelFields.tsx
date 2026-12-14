import { Controller, type UseFormReturn } from 'react-hook-form';
import { FormField, Input, SelectField, Textarea } from '@noix-dev/brix-react';
import { bindText } from '../../lib/formBinding.ts';
import { useT } from '../../i18n/useT.ts';
import { SecretField } from '../../ui/secret-field.tsx';
import type { Channel, Security, Values } from './channelModel.ts';

export interface FieldsProps {
  form: UseFormReturn<Values>;
  /** The message of a field: the client-side rule first, then the hub's. */
  error: (field: keyof Values, key?: string) => string | undefined;
  channel?: Channel;
}

/** EmailFields are the inputs of an e-mail channel. The password is write-only. */
export function EmailFields({ form, error, channel, security }: FieldsProps & { security: Security }) {
  const t = useT();
  return (
    <>
      <div className="grid grid-cols-2 gap-4">
        <FormField id="channel-host" label={t('notifications.form.host')} error={error('host', 'email.host')}>
          {(field) => <Input {...field.attrs} className="font-mono" {...bindText(form, 'host')} />}
        </FormField>
        <FormField id="channel-port" label={t('notifications.form.port')} hint={t('notifications.form.portHint')} error={error('port', 'email.port')}>
          {(field) => <Input {...field.attrs} className="font-mono" inputMode="numeric" {...bindText(form, 'port')} />}
        </FormField>
        <Controller
          control={form.control}
          name="security"
          render={({ field: choice }) => (
            <FormField
              id="channel-security"
              label={t('notifications.form.security')}
              hint={security === 'none' ? t('notifications.form.securityNoneWarning') : undefined}
              error={error('security', 'email.security')}
            >
              {(field) => (
                <SelectField
                  {...field.attrs}
                  ref={choice.ref}
                  name={choice.name}
                  value={choice.value}
                  onValueChange={choice.onChange}
                  onBlur={choice.onBlur}
                  options={[
                    { value: 'starttls', label: t('notifications.form.securityStarttls') },
                    { value: 'tls', label: t('notifications.form.securityTls') },
                    { value: 'none', label: t('notifications.form.securityNone') },
                  ]}
                />
              )}
            </FormField>
          )}
        />
        <FormField id="channel-from" label={t('notifications.form.from')} error={error('from', 'email.from')}>
          {(field) => <Input {...field.attrs} className="font-mono" {...bindText(form, 'from')} />}
        </FormField>
        <FormField id="channel-username" label={t('notifications.form.username')} hint={t('notifications.form.usernameHint')} error={error('username', 'email.username')}>
          {(field) => <Input {...field.attrs} className="font-mono" autoComplete="off" {...bindText(form, 'username')} />}
        </FormField>
        <SecretField
          id="channel-password"
          label={t('notifications.form.password')}
          isSet={channel?.email?.password_set ?? false}
          error={error('password', 'email.password')}
          {...bindText(form, 'password')}
        />
      </div>
      <FormField id="channel-to" label={t('notifications.form.to')} hint={t('notifications.form.toHint')} error={error('to', 'email.to')}>
        {(field) => <Textarea {...field.attrs} className="font-mono" spellCheck={false} {...bindText(form, 'to')} />}
      </FormField>
    </>
  );
}

/** WebhookFields are the inputs of a webhook channel. The signing secret is
 *  write-only and, once set, can only be replaced. */
export function WebhookFields({ form, error, channel }: FieldsProps) {
  const t = useT();
  return (
    <>
      <FormField id="channel-url" label={t('notifications.form.url')} hint={t('notifications.form.urlHint')} error={error('url', 'webhook.url')}>
        {(field) => <Input {...field.attrs} className="font-mono" spellCheck={false} placeholder="https://" {...bindText(form, 'url')} />}
      </FormField>
      <SecretField
        id="channel-signing-secret"
        label={t('notifications.form.signingSecret')}
        hint={t('notifications.form.signingSecretHint')}
        isSet={channel?.webhook?.signing_secret_set ?? false}
        error={error('signing_secret', 'webhook.signing_secret')}
        {...bindText(form, 'signing_secret')}
      />
    </>
  );
}
