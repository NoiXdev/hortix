import { QueryClientProvider, type QueryClient } from '@tanstack/react-query';
import { RouterProvider } from '@tanstack/react-router';
import { I18nProvider } from './i18n/I18nProvider.tsx';
import type { Lang } from './i18n/types.ts';
import type { AppRouter } from './router.tsx';
import { ConfirmProvider } from './ui/confirm.tsx';
import { ToastProvider } from './ui/toast.tsx';

/** App puts the providers around the router: queries, the language (above
 *  everything that shows text), toasts and the confirmation dialog. */
export function App({ router, queryClient, lang }: { router: AppRouter; queryClient: QueryClient; lang?: Lang }) {
  return (
    <QueryClientProvider client={queryClient}>
      <I18nProvider lang={lang}>
        <ToastProvider>
          <ConfirmProvider>
            <RouterProvider router={router} />
          </ConfirmProvider>
        </ToastProvider>
      </I18nProvider>
    </QueryClientProvider>
  );
}
