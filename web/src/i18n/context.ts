import { createContext } from 'react';
import { translate } from './translate.ts';
import type { Lang, TFunction } from './types.ts';

export interface I18nValue {
  lang: Lang;
  /** Switches the UI language and stores the choice (`hortix.lang`). */
  setLang: (lang: Lang) => void;
  t: TFunction;
}

/** Without a provider (component tests) the UI is English. */
export const I18nContext = createContext<I18nValue>({
  lang: 'en',
  setLang: () => {},
  t: (key, vars) => translate('en', key, vars),
});
