import { describe, expect, it } from 'vitest';
import { composeSnippet, ttlMs, validTtl } from './enrollment.ts';

describe('ttlMs', () => {
  it.each([
    ['24h', 86_400_000],
    ['1h30m', 5_400_000],
    ['90m', 5_400_000],
    ['300s', 300_000],
    [' 5m ', 300_000],
    ['', null],
    ['24', null],
    ['1d', null],
    ['1.5h', null],
    ['-5m', null],
  ])('%j is %j ms', (text, ms) => {
    expect(ttlMs(text)).toBe(ms);
  });
});

describe('validTtl', () => {
  it.each([
    ['5m', true],
    ['720h', true],
    ['24h', true],
    ['4m59s', false],
    ['720h1s', false],
    ['soon', false],
  ])('%j → %j', (text, ok) => {
    expect(validTtl(text)).toBe(ok);
  });
});

describe('composeSnippet', () => {
  it('uses the placeholder address while the hub has none', () => {
    const snippet = composeSnippet({ version: '1.0.0', hubUrl: '', token: 'tok', name: 'db-2' });
    expect(snippet).toContain('      HORTIX_HUB_URL: hub.example.com:8443\n');
    expect(snippet).toContain('    image: noixdev/hortix:1.0.0\n');
  });
});
