import { useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Button, FormField, PageHeader, Section, SectionContent, SectionHeader, SectionTitle } from '@noix-dev/brix-react';
import { useT } from '../../i18n/useT.ts';
import { sessionQuery, useSession } from '../../lib/session.ts';
import { LanguageSelect } from '../../ui/language-select.tsx';
import { ManagedBadge } from '../../ui/managed-badge.tsx';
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
        <AccountSection title={t('account.profile.title')}>
          <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-2 text-sm">
            <dt className="text-muted-foreground">{t('account.profile.username')}</dt>
            <dd className="font-mono">{user}</dd>
            <dt className="text-muted-foreground">{t('account.profile.role')}</dt>
            <dd>{t(`shell.roles.${role}`)}</dd>
          </dl>
        </AccountSection>
        <AccountSection title={t('account.password.title')}>
          {session?.managed ? (
            <div className="flex flex-col items-start gap-2">
              <ManagedBadge />
              <p className="text-sm text-muted-foreground">{t('account.password.managed')}</p>
            </div>
          ) : (
            <PasswordForm />
          )}
        </AccountSection>
        <AccountSection title={t('account.totp.title')}>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <p className={totpEnabled ? 'text-sm' : 'text-sm text-muted-foreground'}>{totpEnabled ? t('account.totp.enabled') : t('account.totp.disabled')}</p>
            {totpEnabled ? (
              <Button variant="destructive" onClick={() => setDialog('disable')}>
                {t('account.totp.disable')}
              </Button>
            ) : (
              <Button variant="default" onClick={() => setDialog('enable')}>
                {t('account.totp.enable')}
              </Button>
            )}
          </div>
        </AccountSection>
        <AccountSection title={t('account.language.title')}>
          <FormField id="account-language" label={t('account.language.label')} hint={t('account.language.hint')}>
            {(field) => <LanguageSelect id={field.id} aria-describedby={field.describedBy} />}
          </FormField>
        </AccountSection>
      </div>
      {dialog === 'enable' && <TotpDialog onClose={() => setDialog(null)} />}
      {dialog === 'disable' && <TotpDisableDialog onClose={() => setDialog(null)} />}
    </>
  );
}

// AccountSection is a Brix Section named by its heading (a region).
function AccountSection({ title, children }: { title: string; children: ReactNode }) {
  return (
    <Section region>
      <SectionHeader>
        <SectionTitle as="h2">{title}</SectionTitle>
      </SectionHeader>
      <SectionContent className="flex flex-col gap-4">{children}</SectionContent>
    </Section>
  );
}
