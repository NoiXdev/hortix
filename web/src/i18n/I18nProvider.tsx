import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react';
import { I18nContext, type I18nValue } from './context.ts';
import { initialLang, storeLang } from './lang.ts';
import { translate } from './translate.ts';
import type { Lang } from './types.ts';

/**
 * I18nProvider holds the UI language. It starts in `lang` when given
 * (tests), else in the stored choice or the browser's (lang.ts). setLang
 * switches the whole tree without a reload and stores the choice.
 */
export function I18nProvider({ lang: start, children }: { lang?: Lang; children: ReactNode }) {
  // The document language is set before the tree renders in a language, not
  // in an effect after it: Brix's RelativeTime words its text in the document
  // language, and would otherwise keep the previous one until its next tick.
  const [lang, setActive] = useState<Lang>(() => {
    const first = start ?? initialLang();
    document.documentElement.lang = first;
    return first;
  });

  useEffect(() => {
    document.documentElement.lang = lang;
  }, [lang]);

  const setLang = useCallback((next: Lang) => {
    storeLang(next);
    document.documentElement.lang = next;
    setActive(next);
  }, []);

  const value = useMemo<I18nValue>(
    () => ({ lang, setLang, t: (key, vars) => translate(lang, key, vars) }),
    [lang, setLang],
  );
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}
