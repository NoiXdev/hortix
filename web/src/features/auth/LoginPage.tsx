import { useMemo, useState } from 'react';
import { useForm } from 'react-hook-form';
import { zodResolver } from '@hookform/resolvers/zod';
import { z } from 'zod';
import { useNavigate, useSearch } from '@tanstack/react-router';
import { useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import { isApiError } from '../../api/problem.ts';
import { bindText } from '../../lib/formBinding.ts';
import { useT } from '../../i18n/useT.ts';
import { safeNext, sessionQuery } from '../../lib/session.ts';
import { AuthShell } from '../../ui/auth-shell.tsx';
import { Button, FormField, Input } from '@noix-dev/brix-react';
import { errorText } from '../../ui/errorText.ts';
import { TotpStep } from './TotpStep.tsx';

/** The detail of the 401 for a wrong code: a contract with
 * internal/api/totp.go (loginTOTPOp). Any other 401 of the code step means
 * the challenge is gone. */
const INVALID_CODE = 'invalid code';

interface Credentials {
  username: string;
  password: string;
}

/**
 * LoginPage signs in with username and password, then, for a user with
 * TOTP, with the code (POST /session/totp and the challenge). It then goes
 * to `next` (a path on this site) or the overview.
 *
 * Passwords and codes go through plain requests, not useMutation, so they
 * never sit in the mutation cache. A 429 is not retried: on the code step it
 * is the TOTP lock, shown with the minutes left (Retry-After); on the
 * password step a busy hub, shown with the server's reason.
 *
 * Before leaving, it checks that the browser kept the session cookie (GET
 * /session): a hub whose public URL is https sets a Secure cookie, which a
 * browser on plain http drops. Without the check the route guard would send
 * the user back here without a word.
 */
export function LoginPage() {
  const t = useT();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { next } = useSearch({ from: '/login' });
  const schema = useMemo(
    () => z.object({ username: z.string().trim().min(1, t('common.required')), password: z.string().min(1, t('common.required')) }),
    [t],
  );
  const form = useForm<Credentials>({ resolver: zodResolver(schema), defaultValues: { username: '', password: '' } });
  const {
    handleSubmit,
    resetField,
    formState: { errors },
  } = form;
  const [challenge, setChallenge] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  /** signedIn leaves for `next` once the session cookie works; it returns
   *  false, with the reason shown, when the browser did not keep it. */
  async function signedIn(): Promise<boolean> {
    // A new session starts from an empty cache: nothing of a previous one
    // on this tab may be shown to this user. GET /session (not the login
    // response, which lacks e.g. the config path) then seeds the session
    // the route guard reads, while this page stays until the navigation
    // lands.
    queryClient.clear();
    try {
      await queryClient.fetchQuery(sessionQuery);
    } catch (err) {
      if (isApiError(err, 401)) {
        setError(t('auth.login.cookieDropped'));
        return false;
      }
      // Anything else: the route guard asks again and shows its own error.
    }
    await navigate({ href: safeNext(next), replace: true });
    return true;
  }

  async function submitPassword({ username, password }: Credentials) {
    setBusy(true);
    setError(null);
    try {
      const res = await unwrap(api.POST('/api/v1/session', { body: { username: username.trim(), password } }));
      resetField('password');
      if (res.totp_required && res.challenge) {
        setChallenge(res.challenge);
      } else {
        await signedIn();
      }
    } catch (err) {
      resetField('password');
      setError(isApiError(err, 401) ? t('auth.login.invalid') : errorText(err, t));
    } finally {
      setBusy(false);
    }
  }

  async function submitCode(code: string): Promise<boolean> {
    if (!challenge) return false;
    setBusy(true);
    setError(null);
    try {
      await unwrap(api.POST('/api/v1/session/totp', { body: { challenge, code } }));
      if (await signedIn()) return true;
      // The challenge is spent; signing in again starts at the password.
      setChallenge(null);
      return false;
    } catch (err) {
      if (isApiError(err, 401) && err.detail === INVALID_CODE) {
        setError(t('auth.totp.wrongCode'));
      } else if (isApiError(err, 401)) {
        setChallenge(null);
        setError(t('auth.totp.expired'));
      } else if (isApiError(err, 429)) {
        setError(lockedText(err.retryAfter));
      } else {
        setError(errorText(err, t));
      }
      return false;
    } finally {
      setBusy(false);
    }
  }

  /** The TOTP lock with the minutes left, rounded up, when the hub said. */
  function lockedText(retryAfter: number | undefined): string {
    return retryAfter ? t('auth.totp.locked', { count: Math.ceil(retryAfter / 60) }) : t('auth.totp.lockedLater');
  }

  if (challenge) {
    return (
      <AuthShell title={t('auth.totp.title')}>
        <TotpStep
          busy={busy}
          error={error}
          onSubmit={submitCode}
          onBack={() => {
            setChallenge(null);
            setError(null);
          }}
        />
      </AuthShell>
    );
  }

  return (
    <AuthShell title={t('auth.login.title')}>
      <form noValidate onSubmit={handleSubmit(submitPassword)} className="flex flex-col gap-4">
        <FormField id="login-username" label={t('auth.username')} error={errors.username?.message}>
          {(field) => <Input {...field.attrs} autoComplete="username" {...bindText(form, 'username')} />}
        </FormField>
        <FormField id="login-password" label={t('auth.password')} error={errors.password?.message}>
          {(field) => <Input {...field.attrs} type="password" autoComplete="current-password" {...bindText(form, 'password')} />}
        </FormField>
        {error && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <Button type="submit" variant="default" loading={busy}>
          {t('auth.login.submit')}
        </Button>
      </form>
    </AuthShell>
  );
}
