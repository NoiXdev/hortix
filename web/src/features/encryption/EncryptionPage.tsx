import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Button, CopyButton, PageHeader, Section, SectionContent, SectionDescription, SectionHeader, SectionTitle } from '@noix-dev/brix-react';
import { recipientsQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { RevealDialog } from './RevealDialog.tsx';

/** EncryptionPage lists the age recipients every archive is encrypted to
 *  and lets an admin see the hub's private key once. */
export function EncryptionPage() {
  const t = useT();
  const { isAdmin } = useSession();
  const recipients = useQuery(recipientsQuery);
  const [revealing, setRevealing] = useState(false);
  const rows = recipients.data ?? [];

  return (
    <>
      <PageHeader
        title={t('shell.nav.encryption')}
        actions={isAdmin && (
          <Button variant="destructive" onClick={() => setRevealing(true)}>
            {t('encryption.reveal.button')}
          </Button>
        )}
      />
      <Section region>
        <SectionHeader>
          <SectionTitle as="h2">{t('encryption.recipients.title')}</SectionTitle>
          <SectionDescription>{t('encryption.recipients.hint')}</SectionDescription>
        </SectionHeader>
        <SectionContent className="flex flex-col gap-3">
          <ErrorBanner error={recipients.error} />
          {recipients.isPending && <p className="text-sm text-muted-foreground">{t('common.loading')}</p>}
          {recipients.data && rows.length === 0 && <p className="text-sm text-muted-foreground">{t('encryption.recipients.empty')}</p>}
          {rows.length > 0 && (
            <ul className="flex flex-col divide-y divide-border">
              {rows.map((r) => (
                <Recipient key={r} value={r} />
              ))}
            </ul>
          )}
        </SectionContent>
      </Section>
      {revealing && <RevealDialog onClose={() => setRevealing(false)} />}
    </>
  );
}

function Recipient({ value }: { value: string }) {
  const t = useT();
  return (
    <li className="flex flex-wrap items-center justify-between gap-3 py-2.5">
      <code className="font-mono text-xs break-all">
        {value}
      </code>
      <CopyButton value={value} label={t('common.copyLabel', { name: value })} />
    </li>
  );
}
