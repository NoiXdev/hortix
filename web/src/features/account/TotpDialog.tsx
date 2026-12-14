import { useEffect, useMemo, useRef } from 'react';
import { useForm } from 'react-hook-form';
import { zodResolver } from '@hookform/resolvers/zod';
import { z } from 'zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { QRCodeSVG } from 'qrcode.react';
import { api, unwrap } from '../../api/client.ts';
import { isApiError } from '../../api/problem.ts';
import type { components } from '../../api/schema';
import { bindText } from '../../lib/formBinding.ts';
import { useT } from '../../i18n/useT.ts';
import type { TFunction } from '../../i18n/types.ts';
import { useHoldPage } from '../../lib/holdPage.ts';
import { useOneTimeRequest } from '../../lib/oneTimeRequest.ts';
import { sessionQuery } from '../../lib/session.ts';
import { Button, Dialog, FormField, Input } from '@noix-dev/brix-react';
import { LabelledCopy } from '../../ui/labelled-copy.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { useToast } from '../../lib/toast.ts';

type TotpKey = components['schemas']['TotpSetupOutputBody'];

function schema(t: TFunction) {
  return z.object({
    password: z.string().min(1, t('common.required')),
    code: z
      .string()
      .trim()
      .regex(/^\d{6}$/, t('auth.totp.codeFormat')),
  });
}

type Values = z.infer<ReturnType<typeof schema>>;

/**
 * TotpDialog enables two-factor authentication for the signed-in user. It
 * draws a secret when it opens (POST /session/totp/setup), shows it as a QR
 * code (drawn locally as SVG by qrcode.react) and as text, and confirms it
 * with the password and a current code (POST /session/totp/confirm). On
 * success it refetches the session, whose totp_enabled the account page
 * shows. Mount it conditionally.
 *
 * The secret lives only in this dialog's state (useOneTimeRequest): never
 * in a cache, storage or the URL. Unlike an enrollment token it is not lost
 * when the dialog closes: it stays pending on the hub until confirmed, and
 * reopening draws a new one that replaces it. So Escape and Cancel may
 * close the dialog while the secret is shown. Only while the confirmation
 * runs are the dialog and the page held (Dialog persistent without its close cross, useHoldPage),
 * so its answer is never dropped unseen.
 */
export function TotpDialog({ onClose }: { onClose: () => void }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const setup = useOneTimeRequest(async () => {
    try {
      return await unwrap(api.POST('/api/v1/session/totp/setup'));
    } catch (err) {
      // TOTP is already enabled (in another tab): the page learns it from
      // the session.
      if (isApiError(err, 409)) void queryClient.invalidateQueries({ queryKey: sessionQuery.queryKey });
      throw err;
    }
  });
  // A 409 will not change on a retry; anything else may.
  const retryable = Boolean(setup.error) && !isApiError(setup.error, 409);
  const { run } = setup;
  const started = useRef(false);
  useEffect(() => {
    // Once per dialog, also under StrictMode's second effect run.
    if (started.current) return;
    started.current = true;
    run(undefined);
  }, [run]);

  const confirm = useMutation({
    gcTime: 0,
    mutationFn: (v: Values) => unwrap(api.POST('/api/v1/session/totp/confirm', { body: { password: v.password, code: v.code } })),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: sessionQuery.queryKey });
      toast.success(t('account.totp.setup.done'));
      onClose();
    },
  });
  useHoldPage(confirm.isPending);

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t('account.totp.setup.title')}
      size="md"
      persistent={confirm.isPending}
      // A failed setup offers its own Close button; one is enough.
      hideClose={confirm.isPending || (!setup.data && Boolean(setup.error))}
    >
      {setup.data ? (
        <ConfirmForm secret={setup.data} busy={confirm.isPending} error={confirm.error} onSubmit={(v) => confirm.mutate(v)} onCancel={onClose} />
      ) : (
        <div className="flex flex-col gap-4">
          {setup.busy && <p className="text-sm text-muted-foreground">{t('account.totp.setup.loading')}</p>}
          <ErrorBanner error={setup.error} />
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={onClose}>{setup.error ? t('common.close') : t('common.cancel')}</Button>
            {retryable && (
              <Button variant="default" onClick={() => run(undefined)}>
                {t('common.errors.retry')}
              </Button>
            )}
          </div>
        </div>
      )}
    </Dialog>
  );
}

interface ConfirmFormProps {
  secret: TotpKey;
  busy: boolean;
  error: unknown;
  onSubmit: (v: Values) => void;
  onCancel: () => void;
}

// ConfirmForm shows the secret and asks for the password and a code. A
// wrong one is shown at its field, with the input and the secret kept.
function ConfirmForm({ secret, busy, error, onSubmit, onCancel }: ConfirmFormProps) {
  const t = useT();
  const resolver = useMemo(() => zodResolver(schema(t)), [t]);
  const form = useForm<Values>({ resolver, defaultValues: { password: '', code: '' } });
  const {
    handleSubmit,
    formState: { errors },
  } = form;

  // A wrong code is a 422 here (a 401 would mean the session ended).
  const wrongCode = isApiError(error, 422) && error.detail === 'invalid code';
  const wrongPassword = isApiError(error, 403);

  return (
    <form onSubmit={handleSubmit(onSubmit)} noValidate className="flex flex-col gap-4">
      <p className="text-sm text-muted-foreground">{t('account.totp.setup.scan')}</p>
      <div className="self-center rounded-md bg-white p-3">
        <QRCodeSVG value={secret.otpauth_url} size={176} role="img" aria-label={t('account.totp.setup.qr')} />
      </div>
      <LabelledCopy label={t('account.totp.setup.secret')} value={secret.secret} />
      {Boolean(error) && !wrongCode && !wrongPassword && <ErrorBanner error={error} />}
      <FormField id="totp-password" label={t('account.totp.setup.password')} error={errors.password?.message ?? (wrongPassword ? t('account.wrongPassword') : undefined)}>
        {(field) => <Input {...field.attrs} type="password" autoComplete="current-password" {...bindText(form, 'password')} />}
      </FormField>
      <FormField id="totp-code" label={t('account.totp.setup.code')} error={errors.code?.message ?? (wrongCode ? t('account.totp.setup.wrongCode') : undefined)}>
        {(field) => <Input {...field.attrs} className="font-mono" inputMode="numeric" autoComplete="one-time-code" {...bindText(form, 'code')} />}
      </FormField>
      <div className="flex justify-end gap-2">
        <Button variant="outline" onClick={onCancel} disabled={busy}>
          {t('common.cancel')}
        </Button>
        <Button type="submit" variant="default" loading={busy}>
          {t('account.totp.setup.confirm')}
        </Button>
      </div>
    </form>
  );
}
