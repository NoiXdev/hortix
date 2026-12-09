import { useState, type FormEvent } from 'react';
import { useT } from '../../i18n/useT.ts';
import { Button } from '../../ui/button.tsx';
import { Field, Input } from '../../ui/field.tsx';

/** TotpStep asks for the authenticator code of the login's second step.
 *  A refused code is cleared for the next try. */
export function TotpStep({ busy, error, onSubmit, onBack }: { busy: boolean; error: string | null; onSubmit: (code: string) => Promise<boolean>; onBack: () => void }) {
  const t = useT();
  const [code, setCode] = useState('');

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!(await onSubmit(code.trim()))) setCode('');
  }

  return (
    <form onSubmit={submit} className="flex flex-col gap-4">
      <p className="text-sm text-muted">{t('auth.totp.hint')}</p>
      <Field id="login-code" label={t('auth.totp.code')}>
        <Input
          id="login-code"
          mono
          inputMode="numeric"
          autoComplete="one-time-code"
          maxLength={6}
          required
          // The step replaces the password form; the code field takes the focus.
          autoFocus
          value={code}
          onChange={(e) => setCode(e.target.value.replace(/\D/g, ''))}
        />
      </Field>
      {error && (
        <p role="alert" className="text-sm text-fail">
          {error}
        </p>
      )}
      <Button type="submit" variant="primary" busy={busy}>
        {t('auth.totp.submit')}
      </Button>
      <Button variant="ghost" onClick={onBack}>
        {t('auth.totp.back')}
      </Button>
    </form>
  );
}
