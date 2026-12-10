import { useParams } from '@tanstack/react-router';
import { useT } from '../../i18n/useT.ts';
import { PageHeader } from '../../ui/page-header.tsx';

/** RestoreWizardPlaceholder holds the admin route /jobs/$agent/$job/restore
 *  until the wizard replaces it. */
export function RestoreWizardPlaceholder() {
  const { job } = useParams({ from: '/app/admin/jobs/$agent/$job/restore' });
  const t = useT();
  return <PageHeader title={t('restores.page.title', { job })} />;
}
