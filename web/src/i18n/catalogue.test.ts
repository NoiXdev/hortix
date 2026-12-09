import { describe, expect, it } from 'vitest';
import { en } from './en/index.ts';
import { de } from './de/index.ts';
import { translate } from './translate.ts';

type Leaf = { path: string; value: unknown };

// A plural ({one, other}) is one leaf: its forms belong together.
function isPlural(node: unknown): boolean {
  return node !== null && typeof node === 'object' && Object.keys(node).sort().join() === 'one,other';
}

function leaves(node: unknown, path = ''): Leaf[] {
  if (node !== null && typeof node === 'object' && !isPlural(node)) {
    return Object.entries(node).flatMap(([k, v]) => leaves(v, path ? `${path}.${k}` : k));
  }
  return [{ path, value: node }];
}

function texts(value: unknown): unknown[] {
  return isPlural(value) ? Object.values(value as object) : [value];
}

describe('the catalogue', () => {
  it('has every English key in German', () => {
    const german = new Set(leaves(de).map((l) => l.path));
    const missing = leaves(en)
      .map((l) => l.path)
      .filter((p) => !german.has(p));
    expect(missing).toEqual([]);
  });

  it('has no German key that English lacks', () => {
    const english = new Set(leaves(en).map((l) => l.path));
    expect(leaves(de).map((l) => l.path).filter((p) => !english.has(p))).toEqual([]);
  });

  it.each([
    ['English', en],
    ['German', de],
  ])('has no empty value in %s', (_name, catalogue) => {
    const empty = leaves(catalogue)
      .filter(({ value }) => texts(value).some((v) => typeof v !== 'string' || v.trim() === ''))
      .map(({ path }) => path);
    expect(empty).toEqual([]);
  });

  it('uses the same placeholders in both languages', () => {
    const vars = (v: unknown) =>
      texts(v)
        .flatMap((s) => String(s).match(/\{\w+\}/g) ?? [])
        .sort()
        .join();
    const german = new Map(leaves(de).map((l) => [l.path, l.value]));
    const differ = leaves(en)
      .filter((l) => german.has(l.path) && vars(l.value) !== vars(german.get(l.path)))
      .map((l) => l.path);
    expect(differ).toEqual([]);
  });
});

describe('translate', () => {
  it('fills placeholders', () => {
    expect(translate('en', 'auth.setup.passwordTooShort', { min: 10 })).toBe('At least 10 characters.');
  });

  it('picks the plural form by count', () => {
    expect(translate('en', 'common.items', { count: 1 })).toBe('1 item');
    expect(translate('en', 'common.items', { count: 3 })).toBe('3 items');
    expect(translate('de', 'common.items', { count: 1 })).toBe('1 Eintrag');
  });

  it('answers in German', () => {
    expect(translate('de', 'shell.nav.agents')).toBe('Agenten');
  });
});
