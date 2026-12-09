import type { en } from './en/index.ts';

/** A language the UI speaks. */
export type Lang = 'en' | 'de';

export const LANGS: readonly Lang[] = ['en', 'de'];

/** Each language's name in itself, as a language picker lists them. */
export const LANG_NAMES: Record<Lang, string> = { en: 'English', de: 'Deutsch' };

export function isLang(value: unknown): value is Lang {
  return value === 'en' || value === 'de';
}

/** A text with a count: `t(key, { count })` picks the form. */
export interface Plural {
  one: string;
  other: string;
}

/**
 * Catalogue is the shape of the whole catalogue, taken from the English
 * source. Every German area file is declared against its slice
 * (`export const deAuth: Catalogue['auth'] = {...}`), so a missing or extra
 * key fails `tsc -b`; catalogue.test.ts checks the same at run time and
 * also refuses empty values.
 */
export type Catalogue = typeof en;

type KeyOf<T> = {
  [K in keyof T & string]: T[K] extends string | Plural ? K : `${K}.${KeyOf<T[K]>}`;
}[keyof T & string];

/** Every dotted key of the catalogue, e.g. `'shell.nav.agents'`. */
export type MessageKey = KeyOf<Catalogue>;

/** Placeholder values: `{name}` in a text is replaced by `vars.name`. */
export type Vars = Record<string, string | number>;

export type TFunction = (key: MessageKey, vars?: Vars) => string;
