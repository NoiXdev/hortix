import { useMemo, useState } from 'react';
import { useForm } from 'react-hook-form';
import { zodResolver } from '@hookform/resolvers/zod';
import { z } from 'zod';
import { useNavigate } from '@tanstack/react-router';
import { useQueryClient } from '@tanstack/react-query';
import { api } from '../../api/client.ts';
import { isApiError } from '../../api/problem.ts';
import { bindText } from '../../lib/formBinding.ts';
import { useT } from '../../i18n/useT.ts';
import type { TFunction } from '../../i18n/types.ts';
import { setupStatusQuery } from '../../lib/session.ts';
import { AuthShell } from '../../ui/auth-shell.tsx';
import { Button, FormField, Input } from '@noix-dev/brix-react';
import { errorText } from '../../ui/errorText.ts';
import { useToast } from '../../lib/toast.ts';

/** The hub's minimum password length (config.MinPasswordLength). The
 *  client checks it for a quick answer; the server stays the authority. */
export const MIN_PASSWORD_LENGTH = 10;

function setupSchema(t: TFunction) {
  const required = t('common.required');
  return z
    .object({
      token: z.string().trim().min(1, required),
      username: z.string().trim().min(1, required),
      password: z.string().min(MIN_PASSWORD_LENGTH, t('auth.setup.passwordTooShort', { min: MIN_PASSWORD_LENGTH })),
      repeat: z.string(),
    })
    .refine((v) => v.password === v.repeat, { path: ['repeat'], message: t('auth.setup.mismatch') });
}

type SetupValues = z.infer<ReturnType<typeof setupSchema>>;

/**
 * SetupPage creates the first admin with the setup token the hub logged at
 * start (POST /setup), then sends the new admin to sign in. A refused
 * request keeps the form's input.
 */
export function SetupPage() {
  const t = useT();
  const toast = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const schema = useMemo(() => setupSchema(t), [t]);
  const [error, setError] = useState<string | null>(null);
  const form = useForm<SetupValues>({ resolver: zodResolver(schema), defaultValues: { token: '', username: '', password: '', repeat: '' } });
  const {
    handleSubmit,
    formState: { errors, isSubmitting },
  } = form;

  async function submit(values: SetupValues) {
    setError(null);
    try {
      await api.POST('/api/v1/setup', { body: { token: values.token.trim(), username: values.username.trim(), password: values.password } });
    } catch (err) {
      setError(isApiError(err, 403) ? t('auth.setup.badToken') : errorText(err, t));
      return;
    }
    queryClient.setQueryData(setupStatusQuery.queryKey, { needed: false });
    toast.success(t('auth.login.setupDone'));
    await navigate({ to: '/login', search: {}, replace: true });
  }

  return (
    <AuthShell title={t('auth.setup.title')}>
      <p className="text-sm text-muted-foreground">{t('auth.setup.intro')}</p>
      <form noValidate onSubmit={handleSubmit(submit)} className="flex flex-col gap-4">
        <FormField id="setup-token" label={t('auth.setup.token')} error={errors.token?.message}>
          {(field) => <Input {...field.attrs} className="font-mono" autoComplete="off" spellCheck={false} {...bindText(form, 'token')} />}
        </FormField>
        <FormField id="setup-username" label={t('auth.username')} error={errors.username?.message}>
          {(field) => <Input {...field.attrs} autoComplete="username" {...bindText(form, 'username')} />}
        </FormField>
        <FormField id="setup-password" label={t('auth.password')} error={errors.password?.message}>
          {(field) => <Input {...field.attrs} type="password" autoComplete="new-password" {...bindText(form, 'password')} />}
        </FormField>
        <FormField id="setup-repeat" label={t('auth.setup.repeat')} error={errors.repeat?.message}>
          {(field) => <Input {...field.attrs} type="password" autoComplete="new-password" {...bindText(form, 'repeat')} />}
        </FormField>
        {error && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <Button type="submit" variant="default" loading={isSubmitting}>
          {t('auth.setup.submit')}
        </Button>
      </form>
    </AuthShell>
  );
}
