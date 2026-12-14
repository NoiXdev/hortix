import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { checkTheme, formatThemeReport } from '@noix-dev/brix-tokens/theme-check';
import { describe, expect, it } from 'vitest';

// The theme and the brand tokens are read from their source in brand/, not
// from the copies scripts/brand.mjs makes, so the test needs no build step.
const brandFile = (name: string) => readFileSync(join(import.meta.dirname, '..', '..', '..', 'brand', name), 'utf8');
const css = brandFile('brix-theme.css');
const tokens = brandFile('tokens.css');

const LIGHT = "[data-brix-theme='hortix']";
const DARK = ".dark [data-brix-theme='hortix'],\n[data-brix-theme='hortix'].dark";

/** declarations returns the custom properties of the rule whose selector is
 *  exactly `selector`, comments stripped, values as written. */
function declarations(source: string, selector: string): Record<string, string> {
  const text = `\n${source.replace(/\/\*[\s\S]*?\*\//g, '')}`;
  const start = text.indexOf(`\n${selector} {`);
  if (start < 0) throw new Error(`no rule for ${selector}`);
  const body = text.slice(text.indexOf('{', start) + 1, text.indexOf('}', start));
  const out: Record<string, string> = {};
  for (const m of body.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) out[m[1]] = m[2].trim();
  return out;
}

/** resolve follows `var(--x)` within one rule, as the theme check does. */
function resolve(rule: Record<string, string>, token: string): string {
  const value = rule[token];
  if (value === undefined) throw new Error(`${token} is not declared`);
  const ref = /^var\((--[\w-]+)\)$/.exec(value);
  return ref ? resolve(rule, ref[1]) : value;
}

const colour = (value: string) => value.toLowerCase();
const brand = declarations(tokens, ':root');
const brandToken = (token: string) => colour(resolve(brand, token));
const light = declarations(css, LIGHT);
const dark = declarations(css, DARK);
const modes = { light, dark };

describe('the Hortix Brix theme', () => {
  it('passes the Brix theme check in both modes', () => {
    const report = checkTheme(css, { theme: 'hortix' });
    expect(report.ok, formatThemeReport(report)).toBe(true);
  });

  it('binds the dark mode to the brand tokens', () => {
    const read = (token: string) => colour(resolve(dark, token));
    expect(read('--background')).toBe(brandToken('--hx-ink'));
    expect(read('--card')).toBe(brandToken('--hx-surface'));
    expect(read('--border')).toBe(brandToken('--hx-border'));
    expect(read('--foreground')).toBe(brandToken('--hx-text'));
    expect(read('--brand')).toBe(brandToken('--hx-accent'));
    expect(read('--primary')).toBe(brandToken('--hx-accent'));
    expect(read('--success')).toBe(brandToken('--hx-ok'));
    expect(read('--warning')).toBe(brandToken('--hx-warn'));
    expect(read('--destructive')).toBe(brandToken('--hx-fail'));
  });

  it('binds the light mode to the ink and the deeper gold', () => {
    const read = (token: string) => colour(resolve(light, token));
    expect(read('--foreground')).toBe(brandToken('--hx-ink'));
    expect(read('--background')).toBe(brandToken('--hx-paper'));
    expect(read('--brand')).toBe(brandToken('--hx-accent-dim'));
  });

  it('never binds a status role to the gold', () => {
    for (const [mode, rule] of Object.entries(modes)) {
      const gold = [resolve(rule, '--brand'), resolve(rule, '--primary')].map(colour);
      // --info is bound explicitly, not left to fall back to --primary.
      expect(rule['--info'], `--info (${mode})`).toBeDefined();
      for (const status of ['--success', '--warning', '--destructive', '--info', '--info-on-wash']) {
        expect(gold, `${status} (${mode})`).not.toContain(colour(resolve(rule, status)));
      }
    }
  });

  it('uses the self-hosted Hortix fonts in both modes', () => {
    for (const rule of Object.values(modes)) {
      expect(resolve(rule, '--font-sans')).toBe(resolve(brand, '--hx-font-sans'));
      expect(resolve(rule, '--font-mono')).toBe(resolve(brand, '--hx-font-mono'));
    }
  });
});
