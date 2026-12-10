import { useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { recipientsQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import { Button } from '../../ui/button.tsx';
import { CopyButton } from '../../ui/copy.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { PageHeader } from '../../ui/page-header.tsx';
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
      <PageHeader title={t('shell.nav.encryption')}>
        {isAdmin && (
          <Button variant="danger" onClick={() => setRevealing(true)}>
            {t('encryption.reveal.button')}
          </Button>
        )}
      </PageHeader>
      <section className="flex flex-col gap-3">
        <div>
          <h2 className="text-base font-semibold">{t('encryption.recipients.title')}</h2>
          <p className="text-sm text-muted-foreground">{t('encryption.recipients.hint')}</p>
        </div>
        <ErrorBanner error={recipients.error} />
        {recipients.isPending && <p className="text-sm text-muted-foreground">{t('common.loading')}</p>}
        {recipients.data && rows.length === 0 && <p className="text-sm text-muted-foreground">{t('encryption.recipients.empty')}</p>}
        {rows.length > 0 && (
          <ul className="flex flex-col divide-y divide-border rounded-lg border border-border bg-card">
            {rows.map((r) => (
              <Recipient key={r} value={r} />
            ))}
          </ul>
        )}
      </section>
      {revealing && <RevealDialog onClose={() => setRevealing(false)} />}
    </>
  );
}

function Recipient({ value }: { value: string }) {
  const ref = useRef<HTMLElement>(null);
  return (
    <li className="flex flex-wrap items-center justify-between gap-3 px-4 py-2.5">
      <code ref={ref} className="font-mono text-xs break-all">
        {value}
      </code>
      <CopyButton value={value} name={value} selectTarget={ref} />
    </li>
  );
}
