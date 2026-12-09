import { describe, expect, it } from 'vitest';
import { composeSnippet, ttlMs, validTtl, yamlString } from './enrollment.ts';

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

describe('yamlString', () => {
  it.each([
    ['db-2', '"db-2"'],
    ['123', '"123"'],
    ['true', '"true"'],
    ['01', '"01"'],
    ['[2001:db8::1]:8443', '"[2001:db8::1]:8443"'],
    ['a"b\\c', '"a\\"b\\\\c"'],
    ['line\nbreak', '"line\\nbreak"'],
    ['nel\u0085ls\u2028', '"nel\\u0085ls\\u2028"'],
    ['a$b${HOME}', '"a$$b$${HOME}"'],
  ])('%j → %s', (value, quoted) => {
    expect(yamlString(value)).toBe(quoted);
  });
});

describe('composeSnippet', () => {
  it('quotes the host name and hub address so they stay strings', () => {
    const snippet = composeSnippet({ version: '1.0.0', hubUrl: '[2001:db8::1]:8443', token: 'tok', name: '123' });
    expect(snippet).toContain('    hostname: "123"\n');
    expect(snippet).toContain('      HORTIX_AGENT_NAME: "123"\n');
    expect(snippet).toContain('      HORTIX_HUB_URL: "[2001:db8::1]:8443"\n');
    expect(snippet).toContain('      HORTIX_ENROLL_TOKEN: tok\n');
  });

  it('escapes $ so Compose does not interpolate it', () => {
    const snippet = composeSnippet({ version: '1.0.0', hubUrl: 'hub$x:8443', token: 'tok', name: 'db-2' });
    expect(snippet).toContain('      HORTIX_HUB_URL: "hub$$x:8443"\n');
  });

  it('uses the placeholder address while the hub has none', () => {
    const snippet = composeSnippet({ version: '1.0.0', hubUrl: '', token: 'tok', name: 'db-2' });
    expect(snippet).toContain('      HORTIX_HUB_URL: "hub.example.com:8443"\n');
    expect(snippet).toContain('    image: noixdev/hortix:1.0.0\n');
  });
});
