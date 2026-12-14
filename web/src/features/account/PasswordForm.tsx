import { useMemo } from 'react';
import { useForm } from 'react-hook-form';
import { zodResolver } from '@hookform/resolvers/zod';
import { z } from 'zod';
import { useMutation } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import { isApiError } from '../../api/problem.ts';
import { useT } from '../../i18n/useT.ts';
import type { TFunction } from '../../i18n/types.ts';
import { Button, FormField, Input } from '@noix-dev/brix-react';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { bindText } from '../../lib/formBinding.ts';
import { useToast } from '../../lib/toast.ts';
import { MIN_PASSWORD_LENGTH } from '../auth/SetupPage.tsx';

function schema(t: TFunction) {
  return z
    .object({
      current: z.string().min(1, t('common.required')),
      next: z.string().min(MIN_PASSWORD_LENGTH, t('account.password.tooShort', { min: MIN_PASSWORD_LENGTH })),
      repeat: z.string(),
    })
    .refine((v) => v.next === v.repeat, { path: ['repeat'], message: t('account.password.mismatch') });
}

type Values = z.infer<ReturnType<typeof schema>>;

const EMPTY: Values = { current: '', next: '', repeat: '' };

/**
 * PasswordForm changes the signed-in user's password (PUT /session/password
 * with the current one). A mismatched repeat or a short password is refused
 * before any request; a wrong current password shows at its field with the
 * input kept. The hub ends the user's other sessions and keeps this one.
 * After success, and on the first edit after a refusal, the mutation (which
 * carried both passwords) is reset; after success the fields are cleared
 * too. A config-managed user gets no form (AccountPage).
 */
export function PasswordForm() {
  const t = useT();
  const toast = useToast();
  const resolver = useMemo(() => zodResolver(schema(t)), [t]);
  const form = useForm<Values>({ resolver, defaultValues: EMPTY });
  const {
    handleSubmit,
    reset,
    formState: { errors },
  } = form;

  const change = useMutation({
    gcTime: 0,
    mutationFn: (v: Values) => unwrap(api.PUT('/api/v1/session/password', { body: { current: v.current, new: v.next } })),
    onSuccess: () => {
      reset(EMPTY);
      change.reset();
      toast.success(t('account.password.done'));
    },
  });

  // Editing after a refusal drops the refused request, passwords and all,
  // from the mutation cache (and its message from the form).
  const clearRefusal = () => {
    if (change.isError) change.reset();
  };
  const bind = (name: keyof Values) => bindText(form, name, { onChange: clearRefusal });

  const wrongCurrent = isApiError(change.error, 403);
  // The hub's minimum length is the client's too; a 422 for it still lands
  // at the field.
  const tooShort = isApiError(change.error, 422) && (change.error.detail ?? '').startsWith('password ') ? change.error.detail : undefined;

  return (
    <form aria-label={t('account.password.title')} onSubmit={handleSubmit((v) => change.mutate(v))} noValidate className="flex flex-col gap-4">
      {change.error && !wrongCurrent && !tooShort && <ErrorBanner error={change.error} />}
      <FormField
        id="password-current"
        label={t('account.password.current')}
        error={errors.current?.message ?? (wrongCurrent ? t('account.password.wrongCurrent') : undefined)}
      >
        {(field) => <Input {...field.attrs} type="password" autoComplete="current-password" {...bind('current')} />}
      </FormField>
      <FormField id="password-new" label={t('account.password.new')} error={errors.next?.message ?? tooShort}>
        {(field) => <Input {...field.attrs} type="password" autoComplete="new-password" {...bind('next')} />}
      </FormField>
      <FormField id="password-repeat" label={t('account.password.repeat')} error={errors.repeat?.message}>
        {(field) => <Input {...field.attrs} type="password" autoComplete="new-password" {...bind('repeat')} />}
      </FormField>
      <div className="flex justify-end">
        <Button type="submit" variant="default" loading={change.isPending}>
          {t('account.password.submit')}
        </Button>
      </div>
    </form>
  );
}
