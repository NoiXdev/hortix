import type { ReactNode } from 'react';
import { useT } from '../i18n/useT.ts';
import { LanguageSelect } from './language-select.tsx';
import { Mark } from './mark.tsx';

/** AuthShell frames the pages before sign-in (login, setup): the brand
 *  above one narrow card, and the language switch. */
export function AuthShell({ title, children }: { title: string; children: ReactNode }) {
  const t = useT();
  return (
    <div className="flex min-h-screen flex-col items-center justify-center px-4 py-10">
      <div className="flex w-full max-w-sm flex-col gap-6">
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-3">
            <Mark size={36} />
            <span className="text-xl font-semibold tracking-tight">{t('common.product')}</span>
          </div>
          <LanguageSelect />
        </div>
        <div className="flex flex-col gap-5 rounded-lg border border-border bg-surface p-6">
          <h1 className="text-lg font-semibold">{title}</h1>
          {children}
        </div>
      </div>
    </div>
  );
}
