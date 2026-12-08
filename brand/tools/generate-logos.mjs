import opentype from 'opentype.js';
import fs from 'node:fs';
import path from 'node:path';

const OUT = process.argv[2];
const font = opentype.loadSync(path.join(process.argv[3], 'fonts/ttf/JetBrainsMono-ExtraBold.ttf'));

// ---------- tokens ----------
const T = {
  ink: '#0E1117', surface: '#161B26', border: '#1E2336',
  text: '#F2F4F8', muted: '#6B7280', paper: '#F6F4EF',
  accent: '#FFB020', accentDim: '#C98400',
  ok: '#34D399', warn: '#FB923C', fail: '#F87171', unknown: '#6B7280',
};

// ---------- mark (64 grid) ----------
const BODY = 'M14 28 V49 Q14 55 20 55 H44 Q50 55 50 49 V28';
const HANDLE = 'M26 38 H38';
const mark = (fg, ac, {x = 0, y = 0, s = 1} = {}) =>
  `<g transform="translate(${x} ${y}) scale(${s})" fill="none" stroke-width="5" stroke-linecap="round" stroke-linejoin="round">` +
  `<path d="${BODY}" stroke="${fg}"/>` +
  `<path d="${HANDLE}" stroke="${fg}"/>` +
  `<g transform="rotate(-9 12 20)"><rect x="9" y="12" width="46" height="10" rx="3" stroke="${ac}"/></g></g>`;
// vertical ink extent of the mark on the 64 grid (rotated lid top .. box bottom, incl. stroke)
const MARK_TOP = 2.5, MARK_H = 55;

// ---------- wordmark as outlines ----------
const SIZE = 100;                     // font size units
const TRACK = -0.045 * SIZE;          // letter-spacing
const scale = SIZE / font.unitsPerEm;
function layout(text) {
  let x = 0; const glyphs = [];
  for (const ch of text) {
    const g = font.charToGlyph(ch);
    glyphs.push({ ch, x, path: g.getPath(x, 0, SIZE).toPathData(2) });
    x += g.advanceWidth * scale + TRACK;
  }
  return { glyphs, width: x - TRACK };
}
const wm = layout('hortix');
const capH = font.tables.os2.sCapHeight * scale;        // cap height
const xH = font.tables.os2.sxHeight * scale;
const asc = 0.80 * SIZE;                                 // 'l' ascender approx (measured below)
const lBox = font.charToGlyph('h').getPath(0, 0, SIZE).getBoundingBox();
const pBox = font.charToGlyph('x').getPath(0, 0, SIZE).getBoundingBox();
const top = lBox.y1, bottom = pBox.y2;                   // negative top (y up), positive descender
const wordmarkPaths = (fg, ac) =>
  wm.glyphs.map(g => `<path d="${g.path}" fill="${g.ch === 'x' ? ac : fg}"/>`).join('\n  ');
// trim: measure actual ink bounds
const first = font.charToGlyph('h').getPath(0, 0, SIZE).getBoundingBox().x1;
const lastG = wm.glyphs[wm.glyphs.length - 1];
const lastBox = font.charToGlyph('x').getPath(lastG.x, 0, SIZE).getBoundingBox();
const inkW = lastBox.x2 - first;
const inkH = bottom - top;

function svg(w, h, body, extra = '') {
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${w} ${h}" width="${w}" height="${h}"${extra}>\n${body}\n</svg>\n`;
}
const r2 = n => Math.round(n * 100) / 100;

// wordmark file: viewBox tight to ink, padding 4
const PAD = 4;
const wordmark = (fg, ac) => svg(r2(inkW + 2 * PAD), r2(inkH + 2 * PAD),
  `  <!-- Hortix wordmark · JetBrains Mono ExtraBold, outlined, tracking -0.045em -->\n` +
  `  <g transform="translate(${r2(PAD - first)} ${r2(PAD - top)})">\n  ${wordmarkPaths(fg, ac)}\n  </g>`);

// lockup: mark spans the full ink height of the wordmark (ascender to descender)
const mS = inkH / MARK_H;
const markW = 64 * mS;
const gap = 0.22 * SIZE;
const lockW = markW + gap + inkW, lockH = inkH;
const lockup = (fg, ac) => svg(r2(lockW + 2 * PAD), r2(lockH + 2 * PAD),
  `  <!-- Hortix lockup: mark + wordmark, horizontal -->\n` +
  `  ${mark(fg, ac, { x: r2(PAD), y: r2(PAD - MARK_TOP * mS), s: r2(mS) })}\n` +
  `  <g transform="translate(${r2(PAD + markW + gap - first)} ${r2(PAD - top)})">\n  ${wordmarkPaths(fg, ac)}\n  </g>`);

// banner 1000x320 like the org wordmark
const banner = () => {
  const bs = 1.42;                       // wordmark scale
  const bx = 86;                         // left edge of the mark
  const bh = inkH * bs, bms = bh / MARK_H;   // mark scale for full ink height
  const bTop = (320 - bh) / 2;           // vertically centred
  const bmw = 64 * bms;
  const wx = bx + bmw + 0.22 * SIZE * bs;
  const baseline = bTop - top * bs;
  return svg(1000, 320,
    `  <rect width="1000" height="320" fill="${T.ink}"/>\n` +
    `  <rect x="48" y="${bTop}" width="6" height="${r2(bh)}" fill="${T.accent}"/>\n` +
    `  ${mark(T.text, T.accent, { x: bx, y: r2(bTop - MARK_TOP * bms), s: r2(bms) })}\n` +
    `  <g transform="translate(${r2(wx - first * bs)} ${r2(baseline)}) scale(${bs})">\n  ${wordmarkPaths(T.text, T.accent)}\n  </g>`);
};

// app icon 1024: gold tile, ink box ; avatar 1024: ink tile, light box
const tile = (bg, fg, ac, radius) => svg(1024, 1024,
  `  <rect width="1024" height="1024" rx="${radius}" fill="${bg}"/>\n  ${mark(fg, ac, { x: 128, y: 128, s: 12 })}`);

const files = {
  'logo/hortix-mark.svg': svg(64, 64, `  <!-- Hortix mark · for dark backgrounds -->\n  ${mark(T.text, T.accent)}`),
  'logo/hortix-mark-light.svg': svg(64, 64, `  <!-- Hortix mark · for light backgrounds -->\n  ${mark(T.ink, T.accentDim)}`),
  'logo/hortix-mark-mono.svg': svg(64, 64, `  <!-- Hortix mark · single colour, inherits currentColor -->\n  ${mark('currentColor', 'currentColor')}`),
  'logo/hortix-wordmark.svg': wordmark(T.text, T.accent),
  'logo/hortix-wordmark-light.svg': wordmark(T.ink, T.accentDim),
  'logo/hortix-lockup.svg': lockup(T.text, T.accent),
  'logo/hortix-lockup-light.svg': lockup(T.ink, T.accentDim),
  'logo/hortix-banner.svg': banner(),
  'logo/hortix-app-icon.svg': tile(T.accent, T.ink, T.ink, 224),
  'logo/hortix-avatar.svg': tile(T.ink, T.text, T.accent, 0),
  'favicon/favicon.svg': svg(64, 64, `  <rect width="64" height="64" rx="14" fill="${T.ink}"/>\n  ${mark(T.text, T.accent, { x: 6, y: 6, s: 0.8125 })}`),
};
for (const [f, c] of Object.entries(files)) {
  fs.mkdirSync(path.dirname(path.join(OUT, f)), { recursive: true });
  fs.writeFileSync(path.join(OUT, f), c);
}

// tokens
fs.writeFileSync(path.join(OUT, 'tokens.json'), JSON.stringify({
  name: 'Hortix', org: 'NoiXdev',
  color: T,
  font: { mono: "'JetBrains Mono', 'Fira Code', ui-monospace, Menlo, monospace", sans: "Inter, system-ui, sans-serif" },
  wordmark: { font: 'JetBrains Mono ExtraBold', tracking: '-0.045em', accentGlyph: 'x' },
}, null, 2) + '\n');
fs.writeFileSync(path.join(OUT, 'tokens.css'), `/* Hortix brand tokens · dark-first. Gold is brand only, never a status colour. */
:root {
  --hx-ink: ${T.ink};
  --hx-surface: ${T.surface};
  --hx-border: ${T.border};
  --hx-text: ${T.text};
  --hx-muted: ${T.muted};
  --hx-paper: ${T.paper};
  --hx-accent: ${T.accent};
  --hx-accent-dim: ${T.accentDim};
  --hx-ok: ${T.ok};
  --hx-warn: ${T.warn};
  --hx-fail: ${T.fail};
  --hx-unknown: ${T.unknown};
  --hx-font-mono: 'JetBrains Mono', 'Fira Code', ui-monospace, Menlo, monospace;
  --hx-font-sans: Inter, system-ui, sans-serif;
}
`);
console.log('wordmark ink', r2(inkW), 'x', r2(inkH), '| lockup', r2(lockW), 'x', r2(lockH));
