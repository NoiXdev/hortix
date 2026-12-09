import { isLang, type Lang } from './types.ts';

/** The localStorage key of the language choice. */
export const LANG_STORAGE_KEY = 'hortix.lang';

/**
 * initialLang is the stored choice, else the first of the browser's
 * languages that is German or English, else English. Storage may be
 * unavailable (blocked site data); that is not an error.
 */
export function initialLang(): Lang {
  try {
    const stored = localStorage.getItem(LANG_STORAGE_KEY);
    if (isLang(stored)) return stored;
  } catch {
    // fall through to the browser's languages
  }
  const browser = navigator.languages?.length ? navigator.languages : [navigator.language];
  for (const tag of browser) {
    const base = tag?.toLowerCase().split('-')[0];
    if (isLang(base)) return base;
  }
  return 'en';
}

/** storeLang remembers the choice for the next visit. */
export function storeLang(lang: Lang): void {
  try {
    localStorage.setItem(LANG_STORAGE_KEY, lang);
  } catch {
    // Remembering is a convenience.
  }
}
