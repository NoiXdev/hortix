import { en } from './en/index.ts';
import { de } from './de/index.ts';
import type { Catalogue, Lang, MessageKey, Plural, Vars } from './types.ts';

const CATALOGUES: Record<Lang, Catalogue> = { en, de };

function lookup(catalogue: Catalogue, key: string): unknown {
  let node: unknown = catalogue;
  for (const part of key.split('.')) {
    if (node === null || typeof node !== 'object') return undefined;
    node = (node as Record<string, unknown>)[part];
  }
  return node;
}

function isPlural(value: unknown): value is Plural {
  return value !== null && typeof value === 'object' && 'one' in value && 'other' in value;
}

/**
 * translate returns the text of `key` in `lang`, falling back to English
 * and then to the key itself. `{name}` placeholders are filled from `vars`;
 * a plural picks its form by `vars.count`.
 */
export function translate(lang: Lang, key: MessageKey, vars?: Vars): string {
  const value = lookup(CATALOGUES[lang], key) ?? lookup(en, key);
  let text: string;
  if (typeof value === 'string') {
    text = value;
  } else if (isPlural(value)) {
    const count = Number(vars?.count ?? 0);
    text = new Intl.PluralRules(lang).select(count) === 'one' ? value.one : value.other;
  } else {
    return key;
  }
  if (!vars) return text;
  return text.replace(/\{(\w+)\}/g, (match, name: string) => (name in vars ? String(vars[name]) : match));
}
