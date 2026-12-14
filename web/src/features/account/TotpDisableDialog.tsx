import { useMemo } from 'react';
import { useForm } from 'react-hook-form';
import { zodResolver } from '@hookform/resolvers/zod';
import { z } from 'zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import { isApiError } from '../../api/problem.ts';
import { bindText } from '../../lib/formBinding.ts';
import { useT } from '../../i18n/useT.ts';
import type { TFunction } from '../../i18n/types.ts';
import { sessionQuery } from '../../lib/session.ts';
import { Button, Dialog, FormField, Input } from '@noix-dev/brix-react';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { useToast } from '../../lib/toast.ts';

function schema(t: TFunction) {
  return z.object({ password: z.string().min(1, t('common.required')) });
}

type Values = z.infer<ReturnType<typeof schema>>;

/**
 * TotpDisableDialog turns the signed-in user's two-factor authentication
 * off with the password (DELETE /session/totp), then refetches the session.
 * A wrong password stays in the dialog. The hub ends the user's other
 * sessions. Mount it conditionally.
 */
export function TotpDisableDialog({ onClose }: { onClose: () => void }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const resolver = useMemo(() => zodResolver(schema(t)), [t]);
  const form = useForm<Values>({ resolver, defaultValues: { password: '' } });
  const {
    handleSubmit,
    formState: { errors },
  } = form;

  const disable = useMutation({
    gcTime: 0,
    mutationFn: (v: Values) => unwrap(api.DELETE('/api/v1/session/totp', { body: { password: v.password } })),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: sessionQuery.queryKey });
      toast.success(t('account.totp.off.done'));
      onClose();
    },
  });
  const wrongPassword = isApiError(disable.error, 403);

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t('account.totp.off.title')}
      size="md"
      persistent={disable.isPending}
      hideClose={disable.isPending}
    >
      <form onSubmit={handleSubmit((v) => disable.mutate(v))} noValidate className="flex flex-col gap-4">
        <p className="text-sm">{t('account.totp.off.message')}</p>
        {Boolean(disable.error) && !wrongPassword && <ErrorBanner error={disable.error} />}
        <FormField id="totp-off-password" label={t('account.totp.off.password')} error={errors.password?.message ?? (wrongPassword ? t('account.wrongPassword') : undefined)}>
          {(field) => <Input {...field.attrs} type="password" autoComplete="current-password" autoFocus {...bindText(form, 'password')} />}
        </FormField>
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onClose} disabled={disable.isPending}>
            {t('common.cancel')}
          </Button>
          <Button type="submit" variant="destructive" loading={disable.isPending}>
            {t('account.totp.off.confirm')}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
