import { useMemo } from 'react';
import { useForm } from 'react-hook-form';
import { zodResolver } from '@hookform/resolvers/zod';
import { z } from 'zod';
import { bindText } from '../../lib/formBinding.ts';
import { useT } from '../../i18n/useT.ts';
import { Button, FormField, Input } from '@noix-dev/brix-react';

/** The code as typed, without the spaces some apps show ("123 456"). */
const digits = (code: string) => code.replace(/\s/g, '');

/** TotpStep asks for the authenticator code of the login's second step.
 *  The form checks for six digits; a code the server refuses is cleared for
 *  the next try. */
export function TotpStep({ busy, error, onSubmit, onBack }: { busy: boolean; error: string | null; onSubmit: (code: string) => Promise<boolean>; onBack: () => void }) {
  const t = useT();
  const schema = useMemo(() => z.object({ code: z.string().refine((c) => /^\d{6}$/.test(digits(c)), t('auth.totp.codeFormat')) }), [t]);
  const form = useForm<{ code: string }>({ resolver: zodResolver(schema), defaultValues: { code: '' } });
  const {
    handleSubmit,
    resetField,
    formState: { errors },
  } = form;

  async function submit({ code }: { code: string }) {
    if (!(await onSubmit(digits(code)))) resetField('code');
  }

  return (
    <form noValidate onSubmit={handleSubmit(submit)} className="flex flex-col gap-4">
      <p className="text-sm text-muted-foreground">{t('auth.totp.hint')}</p>
      <FormField id="login-code" label={t('auth.totp.code')} error={errors.code?.message}>
        {(field) => (
          <Input
            {...field.attrs}
            className="font-mono"
            inputMode="numeric"
            autoComplete="one-time-code"
            // The step replaces the password form; the code field takes the focus.
            autoFocus
            {...bindText(form, 'code')}
          />
        )}
      </FormField>
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      <Button type="submit" variant="default" loading={busy}>
        {t('auth.totp.submit')}
      </Button>
      <Button variant="ghost" onClick={onBack}>
        {t('auth.totp.back')}
      </Button>
    </form>
  );
}
