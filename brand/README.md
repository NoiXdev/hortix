# Hortix brand assets

Hortix is a NoiXdev product, sibling of Pulsix. The brand extends the org system
(JetBrains Mono ExtraBold wordmark, ink background) with its own mark and a
gold accent.

## Mark

An archive box with its lid lifted: the box and handle in the foreground colour,
the tilted lid in gold. Two colours, round caps and joins, 5-unit stroke on a
64 grid. Holds up down to 16 px.

| File | Use |
|------|-----|
| `logo/hortix-mark.svg` | dark backgrounds (`#F2F4F8` + `#FFB020`) |
| `logo/hortix-mark-light.svg` | light backgrounds (`#0E1117` + `#C98400`) |
| `logo/hortix-mark-mono.svg` | single colour, inherits `currentColor` |

## Wordmark and lockups

The wordmark is JetBrains Mono ExtraBold, tracking `-0.045em`, with the
final `x` in the accent colour (mirrors the `X` in NoiXdev). Text is
outlined to paths, so no font dependency at render time.

| File | Use |
|------|-----|
| `logo/hortix-wordmark.svg` / `-light.svg` | wordmark only |
| `logo/hortix-lockup.svg` / `-light.svg` | mark + wordmark, horizontal |
| `logo/hortix-banner.svg` | 1000×320 README / social banner on ink |
| `logo/hortix-app-icon.svg` | 1024 rounded tile, ink box on gold |
| `logo/hortix-avatar.svg` | 1024 square, GitHub org / Docker Hub avatar |
| `favicon/` | `favicon.svg`, 16/32 PNG, apple-touch-icon, PWA icons |

PNG exports (1200 px wide) live in `logo/png/`.

## Tokens

`tokens.css` (CSS custom properties, `--hx-*`) and `tokens.json`.

| Token | Value | Role |
|-------|-------|------|
| ink | `#0E1117` | page background (dark-first) |
| surface | `#161B26` | cards, panels |
| border | `#1E2336` | hairlines |
| text | `#F2F4F8` | primary text |
| muted | `#6B7280` | secondary text |
| paper | `#F6F4EF` | light theme background |
| accent | `#FFB020` | brand accent, primary actions, selection |
| accent-dim | `#C98400` | accent on light backgrounds, hover |
| ok / warn / fail / unknown | `#34D399` / `#FB923C` / `#F87171` / `#6B7280` | backup states only, never decorative |

Gold is brand only, never a status colour.

Type: JetBrains Mono for wordmark, hostnames, IDs and values; Inter for UI copy.

## Regenerating

```bash
# needs JetBrains Mono ExtraBold at <fontdir>/fonts/ttf/ (JetBrainsMono-2.304.zip)
cd tools && npm install && node generate-logos.mjs .. <fontdir>
cd .. && for f in logo/*.svg; do rsvg-convert -w 1200 "$f" -o "logo/png/$(basename "${f%.svg}").png"; done
rsvg-convert -w 16  favicon/favicon.svg -o favicon/favicon-16.png
rsvg-convert -w 32  favicon/favicon.svg -o favicon/favicon-32.png
rsvg-convert -w 180 favicon/favicon.svg -o favicon/apple-touch-icon.png
rsvg-convert -w 192 favicon/favicon.svg -o favicon/icon-192.png
rsvg-convert -w 512 favicon/favicon.svg -o favicon/icon-512.png
```
