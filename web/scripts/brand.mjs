// Copies the brand assets the app uses out of ../brand, so the colours, the
// Brix theme, the mark and the favicons have one source. The copies are
// git-ignored; this runs before dev, test and build. The favicons go to
// public/brand/ (served as /brand/...), so files written by hand in public/
// stay tracked.
import { copyFileSync, mkdirSync, readdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const web = join(dirname(fileURLToPath(import.meta.url)), '..');
const brand = join(web, '..', 'brand');

function copy(from, to) {
  mkdirSync(dirname(to), { recursive: true });
  copyFileSync(from, to);
}

copy(join(brand, 'tokens.css'), join(web, 'src', 'styles', 'tokens.css'));
copy(join(brand, 'brix-theme.css'), join(web, 'src', 'styles', 'brix-theme.css'));
copy(join(brand, 'logo', 'hortix-mark.svg'), join(web, 'src', 'brand', 'hortix-mark.svg'));
copy(join(brand, 'logo', 'hortix-mark-light.svg'), join(web, 'src', 'brand', 'hortix-mark-light.svg'));
for (const name of readdirSync(join(brand, 'favicon'))) {
  copy(join(brand, 'favicon', name), join(web, 'public', 'brand', name));
}
