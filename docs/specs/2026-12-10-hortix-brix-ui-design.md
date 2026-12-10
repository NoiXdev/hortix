# Hortix web UI on Brix — design

Status: draft for the owner's approval (2026-12-10).

## Intent

The Hortix web UI (`web/`, React 19, Vite, Tailwind 4) is built on its own
components in `web/src/ui/` (35 files, ~1,400 lines) and its own colours from
`brand/tokens.css`. The other noix tools build on Brix, the organisation's
design system. The owner wants Hortix on Brix too — at least the components —
so Hortix stops carrying its own variants of buttons, tables, dialogs and the
like, and looks and behaves like a sibling of the other tools.

## Goals

- Every page uses `@noix-dev/brix-react` components (public on npm, 1.1.0)
  instead of the own building blocks.
- A Hortix theme defined in the Hortix repo binds Brix's token contract with
  the Hortix brand (gold accent on ink). Brix itself is not changed.
- The theme is checked by Brix's own theme check in the web tests, so a broken
  theme fails the build.
- Dark stays the default; a light mode is available as well (Brix requires
  both modes).
- `web/src/ui/` shrinks to what is genuinely Hortix's own; every own building
  block that Brix replaces is deleted once nothing uses it.

## Non-goals

- No change to the API, the Go code, page structure, routes or copy beyond what
  a component swap needs. No new features.
- No change to Brix. If Brix lacks something Hortix needs, Hortix keeps a small
  local piece and the gap is noted as a Brix follow-up, rather than patching Brix
  in this work.
- No redesign of the brand (logo, wordmark, gold) — the theme expresses the
  existing brand.

## Anti-goals (a failure even if it technically works)

- A wrapper layer that re-exports Brix under Hortix names (`ui/button.tsx`
  calling Brix's Button). That keeps the own layer the owner wants gone.
- Losing behaviour the current UI has and its tests pin: key handling in the
  restore wizard (never in URL, storage, caches), typed confirmation, admin-only
  affordances hidden for viewers, polling, error mapping, accessibility (labels,
  roles, `aria-current`, `role="alert"`).
- Status meaning changing colour: gold stays brand only, never a status colour
  (brand rule); ok/warn/fail/unknown keep their meaning.
- A light mode that is unreadable: both modes must pass the theme check's
  contrast measurements.

## Constraints

- Brix ships `.tsx` source; the three stylesheet lines (`brix-tokens`, the
  theme, `brix-react/styles.css`) must sit in ONE CSS file imported once, or the
  component classes silently drop (Brix `docs/usage.md`).
- The theme lives in the Hortix repo, generated from or kept in step with
  `brand/tokens.css` so the brand has one source (today `web/scripts/brand.mjs`
  copies brand assets into `web/src`). Light-mode values come from the brand's
  existing light variants (`hortix-mark-light.svg`: ink `#0E1117`, gold
  `#C98400`); the rest of the light palette is derived and must pass the check.
- Brix labels: `UiLabelsProvider` with Brix's own `de`/`en` catalogues
  (`@noix-dev/brix-core` catalogues), switched with Hortix's existing language
  setting, so Brix's built-in words follow the UI language.
- Hortix's i18n (en/de, Sie-form) stays the source of all Hortix copy.
- Versions: Hortix uses Vite 8, Vitest 5, TypeScript 5.9; Brix is developed
  against Vite 7, Vitest 4, TypeScript 5.8 and ships source compiled by the
  consumer. Hortix's `tsc -b`, lint and tests must accept Brix's source (verify
  in the first task; pin exact versions as Hortix does today).
- Optional Brix peers (charts, editors, date pickers, `react-aria`) are not
  installed unless a page needs them; none does today.
- Existing gates stay green: `make web-lint web-test web-build web-e2e build`,
  and the embedded SPA build.

## Approaches considered

1. **Pages use Brix directly (chosen by the owner).** Every page imports Brix
   components; `web/src/ui/` keeps only Hortix's own pieces. Done in steps:
   theme and app frame first, then area by area. Removes the own layer.
2. **Own components as thin wrappers around Brix.** Pages almost unchanged,
   `ui/` calls Brix inside. Faster, but keeps exactly the layer the owner wants
   gone.
3. **Theme only.** Own components read Brix's colours. Cheapest, but they are
   not Brix components — does not meet "at least the components".

## Decisions

- Approach 1, in one plan with one task per area.
- The Hortix theme is a CSS file in the Hortix repo under a
  `data-brix-theme='hortix'` selector, light block plus both dark selectors,
  derived from `brand/tokens.css`; the brand script keeps producing it (or a
  test asserts it matches the brand tokens) so the brand has one source.
- A web test runs `checkTheme(css, { theme: 'hortix' })` from
  `@noix-dev/brix-tokens/theme-check` and fails on `!report.ok`.
- `<html data-brix-theme="hortix" class="dark">` by default; the user can switch
  to light (Brix's appearance handling from `@noix-dev/brix-core` /
  `appearance-picker`), remembered like Brix apps do. The marks switch to their
  light variants in light mode.
- Order of work: (1) dependencies, stylesheet, theme, theme check, labels
  provider, appearance; (2) app frame: navigation, page header, user menu,
  toasts, confirm dialog, error/route-error states, auth pages; (3) shared
  page pieces: tables, badges/status, dialogs (delete/duplicate), forms and
  secret fields, copy, relative time; (4) areas: overview, agents, jobs and
  runs, restores (cards, restore page, wizard), targets, policies, credentials,
  notifications, users, audit, encryption, account; (5) delete the unused own
  building blocks, update `CLAUDE.md`/docs and screenshots if any.

Current usage of the own building blocks (imports across the app), as a size
guide: button 34, error-banner 29, toast 21, field 20, table 15, page-header 15,
badge 15, age 14, dialog 10, status 9, managed-badge 6, secret-field 5,
delete-dialog 5, ref-list 4, copy 4, duplicate-dialog 3, confirm 3, the rest 1–2.

Likely mapping (the builder confirms each against Brix's component reference):
button → Button; badge/managed-badge → Badge or Chip; status → StatusDot/Badge
with Hortix's status mapping kept; dialog/delete/duplicate/confirm → Dialog,
ConfirmDialog; toast → Brix toasts (`toast` from brix-core, `useToasts`);
table → Table or DataTable; field/secret-field → FormField + Input/Textarea;
error-banner/route-error → Callout or EmptyState; page-header → PageHeader;
shell/root-layout → Nav (+ Brix frames/containers); user-menu → UserMenu;
age → RelativeTime; copy → Copy; overview tiles → StatTile; restore wizard
steps → Stepper; restore progress steps → Timeline; detail blocks →
DescriptionList. Hortix keeps locally: the mark/wordmark, the auth-shell frame
if Brix has none, the status-to-tone mapping, the language select if Brix's
appearance picker does not cover language.

## Settled before planning (calls made while writing this up)

- **Router links:** Brix is router-agnostic but built for it: `NavItem` takes
  `to` plus an `onNavigate(to, event)` callback (hand it TanStack Router's
  `navigate`, keep `aria-current` from the active route), and `Button` has
  `asChild` to render a router `Link`. Using these is direct Brix use, not the
  banned wrapper layer. A tiny shared helper that binds `onNavigate` to the
  router is fine.
- **Gold:** gold is the brand/primary role (primary buttons, focus rings,
  selected nav), as it is in the current UI (Run now, Next, active nav). Status
  roles take Hortix's tones: ok `#34D399`, warn `#FB923C`, fail `#F87171`,
  unknown `#6B7280` in dark; light-mode equivalents derived to pass the check.
  Gold never carries a status. Readable gold text in light mode uses the deeper
  `#C98400` (or darker if the check demands).
- **Fonts:** keep the current self-hosted `@fontsource` Inter and JetBrains Mono
  (the embedded UI stays offline-capable); the theme points `--font-sans`/mono
  at them. Brix's `fonts.css` is not used.
- **Appearance:** light/dark via Brix's appearance handling, remembered in
  `localStorage` (Brix default; not a secret — the key rule concerns restore
  keys only). Language stays Hortix's own select (Brix's appearance picker has
  no language). First load is always dark, not `prefers-color-scheme`. E2e and
  screenshots run dark.
- **Toasts and confirm:** Brix's `toast()` store lives in `@noix-dev/brix-core`;
  using it is fine (the "no package-level mutable state" rule in `CLAUDE.md`
  governs Hortix's Go packages). Hortix's own toast/confirm contexts go away
  where Brix covers them.
- **Version fallback:** if Brix's source does not compile under Hortix's
  TypeScript/Vite/Vitest, first try configuration (`skipLibCheck`, an `include`
  scoped to Hortix's own sources, Vitest `server.deps.inline`); never downgrade
  Hortix's toolchain or patch Brix. If that does not work, stop and report.
- **Gaps:** where Brix has no close match (typed-confirm delete, secret field
  with reveal, auth frame), keep a small local piece built from Brix primitives
  and list the gap as a Brix follow-up.

## Left to the builder

- The exact Brix component per own block where the mapping above is a guess,
  and the props.
- Whether DataTable or plain Table fits each list (no sorting/filtering
  features are required beyond what exists).
- The light-mode palette values, within the theme check.
- Test updates: tests that assert on own components' markup move to Brix's
  roles/labels; behaviour assertions stay.
