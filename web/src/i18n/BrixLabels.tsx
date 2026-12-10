import type { UiLabels } from '@noix-dev/brix-core';
import de from '@noix-dev/brix-core/catalogues/de.json';
import { UiLabelsProvider } from '@noix-dev/brix-react';
import type { ReactNode } from 'react';
import type { Lang } from './types.ts';
import { useLang } from './useT.ts';

/** Brix's built-in words per UI language; English is Brix's default. */
const LABELS: Record<Lang, Partial<UiLabels>> = { en: {}, de };

/**
 * BrixLabels gives the words Brix components draw themselves (close,
 * pagination, copy confirmation) the active UI language, and follows a
 * switch at run time. It sits inside I18nProvider.
 */
export function BrixLabels({ children }: { children: ReactNode }) {
  const { lang } = useLang();
  return <UiLabelsProvider labels={LABELS[lang]}>{children}</UiLabelsProvider>;
}
