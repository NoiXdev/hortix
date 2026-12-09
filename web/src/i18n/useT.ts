import { useContext } from 'react';
import { I18nContext } from './context.ts';
import type { Lang, TFunction } from './types.ts';

/**
 * useT returns `t(key, vars?)`, the text of a catalogue key in the active
 * language: `t('shell.nav.agents')`, `t('auth.setup.passwordTooShort', { min: 10 })`,
 * `t('common.items', { count: n })`. Keys are type-checked.
 */
export function useT(): TFunction {
  return useContext(I18nContext).t;
}

/** useLang returns the active language and the switch that stores it. */
export function useLang(): { lang: Lang; setLang: (lang: Lang) => void } {
  const { lang, setLang } = useContext(I18nContext);
  return { lang, setLang };
}
