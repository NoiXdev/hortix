import { afterEach, describe, expect, it, vi } from 'vitest';
import { initialLang, LANG_STORAGE_KEY } from './lang.ts';

afterEach(() => {
  vi.restoreAllMocks();
});

describe('initialLang', () => {
  it.each([
    ['the stored choice', 'de', ['en-US'], 'de'],
    ['the stored choice over the browser', 'en', ['de-DE'], 'en'],
    ['the browser, without a stored choice', null, ['de-AT', 'en'], 'de'],
    ['the first German or English browser language', null, ['fr-FR', 'en-GB', 'de'], 'en'],
    ['the browser, past an invalid stored value', 'fr', ['de-CH'], 'de'],
    ['English when nothing fits', null, ['fr-FR', 'it'], 'en'],
    ['English with no browser languages', 'xx', [], 'en'],
  ])('uses %s', (_name, stored, browser, want) => {
    if (stored !== null) localStorage.setItem(LANG_STORAGE_KEY, stored);
    vi.spyOn(navigator, 'languages', 'get').mockReturnValue(browser);
    vi.spyOn(navigator, 'language', 'get').mockReturnValue(browser[0] ?? '');
    expect(initialLang()).toBe(want);
  });

  it('survives storage that refuses access', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    vi.spyOn(navigator, 'languages', 'get').mockReturnValue(['de-DE']);
    expect(initialLang()).toBe('de');
  });
});
