import { QueryClientProvider, type QueryClient } from '@tanstack/react-query';
import { ToastHost } from '@noix-dev/brix-react';
import { RouterProvider } from '@tanstack/react-router';
import { BrixLabels } from './i18n/BrixLabels.tsx';
import { I18nProvider } from './i18n/I18nProvider.tsx';
import type { Lang } from './i18n/types.ts';
import { ConfirmProvider } from './lib/confirm.tsx';
import type { AppRouter } from './router.tsx';

/** App puts the providers around the router: queries, the language (above
 *  everything that shows text, Brix's own words included), toasts and the
 *  confirmation dialog. */
export function App({ router, queryClient, lang }: { router: AppRouter; queryClient: QueryClient; lang?: Lang }) {
  return (
    <QueryClientProvider client={queryClient}>
      <I18nProvider lang={lang}>
        <BrixLabels>
          <ConfirmProvider>
            <RouterProvider router={router} />
          </ConfirmProvider>
          <ToastHost />
        </BrixLabels>
      </I18nProvider>
    </QueryClientProvider>
  );
}
