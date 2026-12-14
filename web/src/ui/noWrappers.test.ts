import { readdirSync, readFileSync, statSync } from 'node:fs';
import { basename, join, relative } from 'node:path';
import { describe, expect, it } from 'vitest';

// src/ui holds only Hortix's own pieces: compositions of Brix parts with
// Hortix's domain in them. A file that merely renames a Brix component, or
// presets its props, is the wrapper layer the Brix move removed (the call
// site uses the Brix component itself). This suite reads the sources.

const SRC = join(import.meta.dirname, '..');
const UI = import.meta.dirname;
const BRIX = '@noix-dev/brix-react';

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) return sources(path);
    return /\.tsx?$/.test(name) && !name.endsWith('.d.ts') ? [path] : [];
  });
}

const isTest = (path: string) => /\.test\.tsx?$/.test(path);
const read = (path: string) => readFileSync(path, 'utf8');
const uiModules = readdirSync(UI)
  .map((name) => join(UI, name))
  .filter((path) => /\.tsx?$/.test(path) && !isTest(path));

// Components that draw no Brix part, and why each is still Hortix's own.
const DRAWS_NO_BRIX: Record<string, string> = {
  'mark.tsx': 'the brand mark, two images',
  'ref-list.tsx': 'a list of router links in Brix colour roles; Brix has no list of router links',
  'root-layout.tsx': 'the root route: an outlet and the session-expiry listener',
};

/** brixBindings returns the local names a source imports from Brix. */
function brixBindings(source: string): string[] {
  const names: string[] = [];
  for (const m of source.matchAll(/import\s+(?:type\s+)?\{([^}]*)\}\s+from\s+'@noix-dev\/brix-react'/g)) {
    for (const part of m[1].split(',')) {
      const name = part.trim().replace(/^type\s+/, '');
      if (name) names.push(name.split(/\s+as\s+/).pop()!.trim());
    }
  }
  return names;
}

describe('src/ui', () => {
  it.each(uiModules.map((p) => [basename(p), p]))('%s re-exports no Brix component', (_name, path) => {
    const source = read(path);
    expect(source).not.toMatch(/export\s+(?:type\s+)?(?:\*|\{[^}]*\})\s+from\s+'@noix-dev\/brix-react'/);
    for (const name of brixBindings(source)) {
      // export const Button = BrixButton; export { BrixButton as Button }; export default BrixButton
      expect(source).not.toMatch(new RegExp(`export\\s+(?:const|let|var)\\s+\\w+\\s*(?::[^=]+)?=\\s*${name}\\s*;`));
      expect(source).not.toMatch(new RegExp(`export\\s*\\{[^}]*\\b${name}\\b[^}]*\\}\\s*;`));
      expect(source).not.toMatch(new RegExp(`export\\s+default\\s+${name}\\s*;`));
    }
  });

  it.each(uiModules.filter((p) => p.endsWith('.tsx')).map((p) => [basename(p), p]))('component %s is built from Brix', (name, path) => {
    if (name in DRAWS_NO_BRIX) return;
    expect(read(path)).toContain(`from '${BRIX}'`);
  });

  it('keeps no module the app no longer imports', () => {
    const others = sources(SRC).filter((p) => !isTest(p));
    const unused = uiModules.filter((path) => {
      const stem = basename(path).replace(/\.tsx?$/, '');
      const ref = new RegExp(`from\\s+'[./]*(?:ui/|\\./)${stem}(?:\\.tsx?)?'`);
      return !others.some((other) => other !== path && ref.test(read(other)));
    });
    expect(unused.map((p) => relative(SRC, p))).toEqual([]);
  });
});

describe('the app', () => {
  const app = sources(SRC).filter((p) => !p.endsWith('noWrappers.test.ts'));

  it('keeps the legacy colour utilities out', () => {
    const legacy = /\b(bg|text|border)-(ink|surface|text|ok|warn|fail|unknown|accent-dim)\b/;
    expect(app.filter((p) => legacy.test(read(p))).map((p) => relative(SRC, p))).toEqual([]);
  });

  it('draws no hand-made notice boxes (a Brix Callout takes the tone)', () => {
    const toneBox = /\b(bg|border)-(warning|destructive|success|info)\/\d+/;
    expect(app.filter((p) => !isTest(p) && toneBox.test(read(p))).map((p) => relative(SRC, p))).toEqual([]);
  });
});
