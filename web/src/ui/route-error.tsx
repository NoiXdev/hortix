import { Link, useRouter } from '@tanstack/react-router';
import { useT } from '../i18n/useT.ts';
import { Button } from './button.tsx';
import { buttonClass } from './buttonStyles.ts';
import { ErrorBanner } from './error-banner.tsx';

/** RouteError replaces a page whose loading failed (the hub could not be
 *  reached while the route guard asked it), with a retry. */
export function RouteError({ error }: { error: unknown }) {
  const t = useT();
  const router = useRouter();
  return (
    <div className="mx-auto flex max-w-lg flex-col gap-4 px-4 py-16">
      <h1 className="text-lg font-semibold">{t('common.errors.pageFailed')}</h1>
      <ErrorBanner error={error} />
      <div>
        <Button onClick={() => void router.invalidate()}>{t('common.errors.retry')}</Button>
      </div>
    </div>
  );
}

/** NotFound answers a path no route matches. */
export function NotFound() {
  const t = useT();
  return (
    <div className="mx-auto flex max-w-lg flex-col gap-4 px-4 py-16">
      <h1 className="text-lg font-semibold">{t('common.errors.notFound')}</h1>
      <div>
        <Link to="/" className={buttonClass()}>
          {t('common.errors.toOverview')}
        </Link>
      </div>
    </div>
  );
}
