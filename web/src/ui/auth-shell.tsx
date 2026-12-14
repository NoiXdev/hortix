import type { ReactNode } from 'react';
import { Card, CardContent, CardHeader, CardTitle } from '@noix-dev/brix-react';
import { useT } from '../i18n/useT.ts';
import { LanguageSelect } from './language-select.tsx';
import { Mark } from './mark.tsx';

/** AuthShell frames the pages before sign-in (login, setup): the brand and
 *  the language switch above one narrow Brix card, whose title is the
 *  page's heading. Hortix's own: Brix has no frame for sign-in pages. */
export function AuthShell({ title, children }: { title: string; children: ReactNode }) {
  const t = useT();
  return (
    <div className="flex min-h-screen flex-col items-center justify-center bg-background px-4 py-10">
      <div className="flex w-full max-w-sm flex-col gap-6">
        <div className="flex items-center justify-between gap-3">
          <div className="flex items-center gap-3">
            <Mark size={36} />
            <span className="text-xl font-semibold tracking-tight">{t('common.product')}</span>
          </div>
          <LanguageSelect className="w-auto" />
        </div>
        <Card className="gap-5 py-6">
          <CardHeader className="px-6">
            <CardTitle as="h1" size="lg" className="font-semibold">
              {title}
            </CardTitle>
          </CardHeader>
          <CardContent className="flex flex-col gap-5 px-6">{children}</CardContent>
        </Card>
      </div>
    </div>
  );
}
