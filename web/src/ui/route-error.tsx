import { Link, useRouter } from '@tanstack/react-router';
import { Button, EmptyState } from '@noix-dev/brix-react';
import { useT } from '../i18n/useT.ts';
import { errorText } from './errorText.ts';

/** RouteError replaces a page whose loading failed (the hub could not be
 *  reached while the route guard asked it): Brix's page-size error state
 *  with the failure's text and Brix's retry. Announced, since it replaces the
 *  page. */
export function RouteError({ error }: { error: unknown }) {
  const t = useT();
  const router = useRouter();
  return (
    <EmptyState
      role="alert"
      variant="error"
      size="page"
      title={t('common.errors.pageFailed')}
      description={errorText(error, t)}
      onRetry={() => void router.invalidate()}
    />
  );
}

/** NotFound answers a path no route matches: Brix's page-size not-found
 *  state with a way back to the overview. */
export function NotFound() {
  const t = useT();
  return (
    <EmptyState
      variant="not-found"
      size="page"
      title={t('common.errors.notFound')}
      actions={
        <Button asChild>
          <Link to="/">{t('common.errors.toOverview')}</Link>
        </Button>
      }
    />
  );
}
