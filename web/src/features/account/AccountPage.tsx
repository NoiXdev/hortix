import { useId, useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useT } from '../../i18n/useT.ts';
import { sessionQuery, useSession } from '../../lib/session.ts';
import { Button } from '../../ui/button.tsx';
import { Field } from '../../ui/field.tsx';
import { LanguageSelect } from '../../ui/language-select.tsx';
import { ManagedBadge } from '../../ui/managed-badge.tsx';
import { PageHeader } from '../../ui/page-header.tsx';
import { PasswordForm } from './PasswordForm.tsx';
import { TotpDialog } from './TotpDialog.tsx';
import { TotpDisableDialog } from './TotpDisableDialog.tsx';

/**
 * AccountPage is the signed-in user's own page, for every role: who they
 * are, the password (not for a config-managed user, whose password the
 * hub refuses to change), two-factor authentication (both per GET /session)
 * and the interface language (stored by the i18n provider in hortix.lang).
 */
export function AccountPage() {
  const t = useT();
  const { user, role } = useSession();
  const session = useQuery(sessionQuery).data;
  const totpEnabled = session?.totp_enabled ?? false;
  const [dialog, setDialog] = useState<'enable' | 'disable' | null>(null);

  return (
    <>
      <PageHeader title={t('shell.nav.account')} />
      <div className="flex max-w-2xl flex-col gap-6">
        <Section title={t('account.profile.title')}>
          <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-2 text-sm">
            <dt className="text-muted-foreground">{t('account.profile.username')}</dt>
            <dd className="font-mono">{user}</dd>
            <dt className="text-muted-foreground">{t('account.profile.role')}</dt>
            <dd>{t(`shell.roles.${role}`)}</dd>
          </dl>
        </Section>
        <Section title={t('account.password.title')}>
          {session?.managed ? (
            <div className="flex flex-col items-start gap-2">
              <ManagedBadge />
              <p className="text-sm text-muted-foreground">{t('account.password.managed')}</p>
            </div>
          ) : (
            <PasswordForm />
          )}
        </Section>
        <Section title={t('account.totp.title')}>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <p className={totpEnabled ? 'text-sm' : 'text-sm text-muted-foreground'}>{totpEnabled ? t('account.totp.enabled') : t('account.totp.disabled')}</p>
            {totpEnabled ? (
              <Button variant="danger" onClick={() => setDialog('disable')}>
                {t('account.totp.disable')}
              </Button>
            ) : (
              <Button variant="primary" onClick={() => setDialog('enable')}>
                {t('account.totp.enable')}
              </Button>
            )}
          </div>
        </Section>
        <Section title={t('account.language.title')}>
          <Field id="account-language" label={t('account.language.label')} hint={t('account.language.hint')}>
            <LanguageSelect id="account-language" />
          </Field>
        </Section>
      </div>
      {dialog === 'enable' && <TotpDialog onClose={() => setDialog(null)} />}
      {dialog === 'disable' && <TotpDisableDialog onClose={() => setDialog(null)} />}
    </>
  );
}

// Section is a card named by its heading (a region).
function Section({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <section aria-labelledby={id} className="flex flex-col gap-4 rounded-lg border border-border bg-card p-4">
      <h2 id={id} className="text-base font-semibold">
        {title}
      </h2>
      {children}
    </section>
  );
}
