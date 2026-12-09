import { useT } from '../i18n/useT.ts';
import type { MessageKey } from '../i18n/types.ts';
import { PageHeader } from './page-header.tsx';

/** Placeholder stands in for a page a later change builds; the route that
 *  renders it already exists, so the navigation never leads nowhere. */
export function Placeholder({ title }: { title: MessageKey }) {
  const t = useT();
  return (
    <>
      <PageHeader title={t(title)} />
      <p className="text-sm text-muted">{t('shell.placeholder')}</p>
    </>
  );
}
