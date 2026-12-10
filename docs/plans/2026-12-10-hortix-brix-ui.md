# Hortix web UI on Brix Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every page of the Hortix SPA uses `@noix-dev/brix-react` components on a Hortix theme for Brix's token contract, and the own building blocks in `web/src/ui/` that Brix replaces are gone.

**Architecture:** One CSS root imports Brix's tokens, the Hortix theme and Brix's component styles. The theme lives in `brand/` next to the brand tokens and is copied into the app by `web/scripts/brand.mjs`, the same way `tokens.css` is copied today. Pages import Brix components directly. Hortix keeps only app services (toast and confirm hooks) and domain pieces: the mark, the status-to-tone mapping, the managed badge, the secret field, the typed-confirm delete dialog and the auth frame. The work goes foundation first, then app services, frame, primitives, forms, tables and dialogs, area compositions, and cleanup.

**Tech Stack:** React 19.3, Vite 8.4, Vitest 5.1, TypeScript 5.9, Tailwind 4.3.5, TanStack Router and Query, `@noix-dev/brix-react`/`-core`/`-tokens` 1.1.0 from npm.

**Spec:** `docs/specs/2026-12-10-hortix-brix-ui-design.md`. Read its "Settled before planning" section; it is binding.

## Global Constraints

- Brix packages are pinned exactly, like every Hortix web dependency: `"@noix-dev/brix-react": "1.1.0"`, `"@noix-dev/brix-core": "1.1.0"`, `"@noix-dev/brix-tokens": "1.1.0"`. Brix's optional peers (chart.js, codemirror, tiptap, react-aria, cropperjs) are NOT installed.
- The three Brix stylesheet lines sit in ONE file, `web/src/styles/index.css`, in this order after `@import 'tailwindcss';`: `@import '@noix-dev/brix-tokens';`, `@import './brix-theme.css';`, `@import '@noix-dev/brix-react/styles.css';`.
- Theme name: `hortix`. Root element: `<html lang="en" data-brix-theme="hortix" class="dark">`. Appearance storage prefix: `hortix` (keys `hortix.theme`, `hortix.mode`, …). First load is dark: `defaultMode: 'dark'`, never `prefers-color-scheme`.
- Dark-mode brand values come verbatim from `brand/tokens.css`: background `#0E1117`, card/surface `#161B26`, border `#1E2336`, foreground `#F2F4F8`, muted-foreground `#6B7280`, brand/primary `#FFB020`, ok/success `#34D399`, warn/warning `#FB923C`, fail/destructive `#F87171`. Light mode: foreground `#0E1117`, brand `#C98400` (or darker if the theme check demands it). The other light values are derived.
- Gold is never a status colour. Statuses use success, warning, destructive and muted. Gold is primary: primary buttons, focus ring, the selected nav entry.
- Fonts stay self-hosted `@fontsource` Inter 400/600 and JetBrains Mono 400. The theme sets `--font-sans`/`--font-mono` to the existing `--hx-font-sans`/`--hx-font-mono` stacks. Brix's `fonts.css` is not imported.
- No wrapper layer. No Hortix file re-exports or renames a Brix component. Pages import from `@noix-dev/brix-react` directly. A local file is allowed only for app services and domain pieces Brix lacks (listed per task).
- Router links: `NavItem` gets `to` plus `onNavigate`, bound to TanStack Router's `navigate` (call `event.preventDefault()` and `navigate({ to })`). A button that navigates is `<Button asChild><Link …/></Button>`.
- Brix built-in words follow the Hortix language. `UiLabelsProvider` gets the `de` catalogue from `@noix-dev/brix-core/catalogues/de.json` when the UI language is `de`, and no overrides for `en`.
- Never patch Brix and never downgrade Hortix's toolchain. If Brix source does not compile, try configuration first (`skipLibCheck`, tsconfig `include` scoped to `src`, Vitest `server.deps.inline: [/@noix-dev\//]`). If that fails, stop and report BLOCKED.
- Behaviour pinned by today's tests stays:
  - restore keys are never put in URL, storage or query caches;
  - typed confirmation still gates destructive actions;
  - admin-only affordances stay hidden for viewers;
  - polling, error mapping, and `role="alert"`/labels/`aria-current` keep working.
  - Tests that assert on the old components' markup or classes move to roles and labels. Behaviour assertions are not weakened.
- Hortix copy stays in `web/src/i18n` (en/de, Sie-form). Each new string goes into both catalogues, and `catalogue.test.ts` stays green.
- Gates after every task: `make web-lint web-test web-build` green. After Tasks 3, 6 and 8 also `make web-e2e`, and `make build` at the end.
- Conventional Commits, footer `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Work happens on branch `feat/brix-ui`. Never push.

## Review Focus

1. **Stored appearance is garbage or from another app** (e.g. `hortix.mode = "purple"`, `hortix.theme = "kingfisher"`): the app must still start dark on the `hortix` theme. Pinned in Task 1.
2. **Language switched at runtime to German:** Brix's own words (dialog close, pagination, copy confirmation) must switch too, not stay English. Pinned in Task 1.
3. **Error toast for an API problem or an unreachable hub:**
   - an API problem shows its problem detail;
   - a network failure shows the "hub cannot be reached" text;
   - in both cases the toast stays until closed.

   Pinned in Task 2.
4. **Escape or backdrop on a confirm dialog:** resolves `false`, runs nothing, and returns focus to the trigger. Pinned in Task 2.
5. **Appearance storage next to the restore wizard:** after a full wizard run with a key, `localStorage`/`sessionStorage` hold only `hortix.*` appearance keys and no key material. Pinned in Task 7.

---

### Task 1: Foundation — Brix packages, Hortix theme, tokens and appearance

**Files:**
- Modify: `web/package.json`, `web/package-lock.json` (pinned deps)
- Create: `brand/brix-theme.css` (the Hortix theme, light block plus both dark selectors, every role of `@noix-dev/brix-tokens/contract.json`; use `~/_dev/noix-brix/packages/tokens/src/themes/noix.css` as the structural model)
- Modify: `web/scripts/brand.mjs` (also copy `brand/brix-theme.css` → `web/src/styles/brix-theme.css`), `.gitignore` (add `web/src/styles/brix-theme.css`)
- Modify: `web/src/styles/index.css` (Brix imports per Global Constraints; delete the Hortix `@theme inline` colour aliases; keep the `@fontsource` imports; `html { color-scheme }` follows the mode)
- Modify: every `.tsx` using the legacy colour utilities (codemod, table below)
- Modify: `web/index.html` (`<html lang="en" data-brix-theme="hortix" class="dark">`)
- Create: `web/src/lib/appearance.ts`
- Modify: `web/src/main.tsx` (call `startAppearance()` before `createRoot`)
- Modify: `web/src/App.tsx` (add `BrixLabels` inside `I18nProvider`)
- Create: `web/src/i18n/BrixLabels.tsx`
- Modify: `brand/README.md` (one paragraph: the Brix theme and the light values)
- Test: `web/src/styles/brixTheme.test.ts`, `web/src/lib/appearance.test.ts`, `web/src/i18n/BrixLabels.test.tsx`

Legacy colour utility codemod. Opacity suffixes are kept (`bg-warn/10` → `bg-warning/10`).

| old | new |
|---|---|
| `bg-ink` | `bg-background` |
| `text-ink` | `text-background` |
| `bg-surface` | `bg-card` |
| `text-text` | `text-foreground` |
| `text-muted`, `text-unknown` | `text-muted-foreground` |
| `border-muted` | `border-muted-foreground` |
| `text-accent`, `bg-accent`, `border-accent`, `outline-accent` | `text-primary`, `bg-primary`, `border-primary`, `outline-primary` |
| `bg-accent-dim` | `bg-brand-dark` |
| `text-ok` | `text-success` |
| `text-warn`, `bg-warn/*`, `border-warn/*` | `text-warning`, … |
| `text-fail`, `bg-fail/*`, `border-fail*` | `text-destructive`, … |
| `border-border`, `divide-border` | unchanged |

**Interfaces:**
- Produces:
  - `startAppearance(): void` in `web/src/lib/appearance.ts`. It calls `initAppearance('hortix', 'hortix', ['hortix'], { defaultMode: 'dark' })` from `@noix-dev/brix-core`.
  - `APPEARANCE_PREFIX = 'hortix'` and `THEMES = ['hortix'] as const`, used by Task 3's appearance picker.
  - `BrixLabels({ children }): JSX.Element` in `web/src/i18n/BrixLabels.tsx`. It reads `useLang()`, or whatever `i18n/context.ts` exposes for the current language.
  - The Tailwind colour names from the table above, which every later task uses.

- [ ] **Step 1: Write the failing tests**

`brixTheme.test.ts`: reads `brand/brix-theme.css` and `brand/tokens.css` from disk.
```ts
it('passes the Brix theme check in both modes', () => {
  const report = checkTheme(css, { theme: 'hortix' });
  expect(report.ok, formatThemeReport(report)).toBe(true);
});
it('binds the dark mode to the brand tokens', () => {
  // parse the `.dark [data-brix-theme='hortix'], [data-brix-theme='hortix'].dark` block
  expect(dark['--background']).toBe(brandToken('--hx-ink'));        // #0E1117
  expect(dark['--card']).toBe(brandToken('--hx-surface'));           // #161B26
  expect(dark['--foreground']).toBe(brandToken('--hx-text'));        // #F2F4F8
  expect(dark['--brand']).toBe(brandToken('--hx-accent'));           // #FFB020
  expect(dark['--success']).toBe(brandToken('--hx-ok'));
  expect(dark['--warning']).toBe(brandToken('--hx-warn'));
  expect(dark['--destructive']).toBe(brandToken('--hx-fail'));
});
it('never binds a status role to the gold', () => { /* success, warning, destructive in both modes !== --brand */ });
```
`appearance.test.ts` (jsdom, `localStorage` cleared before each):
```ts
it('starts dark on the hortix theme with nothing stored', () => {
  startAppearance();
  expect(document.documentElement.classList.contains('dark')).toBe(true);
  expect(document.documentElement.dataset.brixTheme).toBe('hortix');
});
it('falls back to dark/hortix from garbage or a foreign theme', () => {
  localStorage.setItem('hortix.mode', 'purple');
  localStorage.setItem('hortix.theme', 'kingfisher');
  startAppearance();
  // dark class set, data-brix-theme === 'hortix'
});
it('honours a stored light mode', () => { localStorage.setItem('hortix.mode', 'light'); /* no dark class */ });
```
`BrixLabels.test.tsx`: render a Brix component with a built-in label inside `I18nProvider lang="de"` + `BrixLabels`, e.g. `CopyButton`, whose accessible name comes from `useUiLabels()`. Expect the German label from `de.json`. Then switch the language to `en` the way the language select does, and expect the English label.

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd web && npx vitest run src/styles/brixTheme.test.ts src/lib/appearance.test.ts src/i18n/BrixLabels.test.tsx`
Expected: FAIL. The Brix packages are not installed and the modules are missing.

- [ ] **Step 3: Install the Brix packages pinned (`npm install -E @noix-dev/brix-react@1.1.0 @noix-dev/brix-core@1.1.0 @noix-dev/brix-tokens@1.1.0`) and check the toolchain**

Run: `cd web && npx tsc -b && npx vitest run && npx eslint .`
Expected: still green. If Brix source breaks any of the three, apply the configuration fallbacks from Global Constraints. ESLint must ignore `node_modules` (it does). Record what was needed in the report.

- [ ] **Step 4: Write `brand/brix-theme.css`, the copy in `brand.mjs`, the `index.css` imports, `index.html`, `appearance.ts`, `BrixLabels.tsx`, and run the codemod**

- [ ] **Step 5: Run the new tests and the whole suite**

Run: `make web-lint web-test web-build`
Expected: PASS, about 435 tests plus the new ones.

- [ ] **Step 6: Look at it**

Run `npm run dev` against a hub, or build and serve. Take one screenshot each of overview and a job page, dark and light. The pages should keep their layout, on Brix tokens. Put the screenshots in the report.

- [ ] **Step 7: Commit**

```bash
git add -A web brand .gitignore
git commit -m "feat(web): add the Hortix Brix theme and Brix tokens"
```

---

### Task 2: App services — toasts and confirm on Brix

**Files:**
- Create: `web/src/lib/toast.ts` (replaces `ui/toast.tsx` + `ui/toastContext.ts`)
- Create: `web/src/lib/confirm.tsx` (replaces `ui/confirm.tsx` + `ui/confirmContext.ts`)
- Modify: `web/src/App.tsx` (drop `ToastProvider`; mount Brix `<ToastHost />` once; `ConfirmProvider` from `lib/confirm.tsx`)
- Modify: all 21 `useToast` importers and 3 `useConfirm` importers (path change only)
- Delete: `ui/toast.tsx`, `ui/toastContext.ts`, `ui/confirm.tsx`, `ui/confirmContext.ts`, and their tests, which move into the new test files
- Test: `web/src/lib/toast.test.tsx`, `web/src/lib/confirm.test.tsx`

**Interfaces:**
- Consumes: `BrixLabels` (Task 1).
- Produces:
  - `useToast(): ToastApi` from `web/src/lib/toast.ts`. `ToastApi` is unchanged: `{ success(text: string): void; error(err: unknown): void }`. `success` → `toast.success(text)` from `@noix-dev/brix-core`. `error` → `toast.error(message)`, with the message built by the same mapping as today: ApiError problem detail, the hub-unreachable text, or the string itself. Error toasts stay until closed.
  - `ConfirmProvider` and `useConfirm(): ConfirmFn` from `web/src/lib/confirm.tsx`. `ConfirmOptions`/`ConfirmFn` are unchanged. It renders one Brix `ConfirmDialog` (`tone: 'danger'` when the options say destructive) and resolves the promise.

- [ ] **Step 1: Write the failing tests**

Move today's toast and confirm tests to the new paths, keeping their behavioural assertions. Add:
```ts
it('keeps an API problem toast until it is closed', async () => {
  // error(new ApiError(problem with detail 'target in use')) → text visible; advance fake timers 60s → still visible; click close → gone
});
it('shows the hub-unreachable text for a network failure', () => { /* error(new TypeError('Failed to fetch')) → t('common.errors.unreachable') text */ });
it('resolves false on Escape and returns focus to the trigger', async () => {
  // button opens confirm; Escape → promise false, onConfirm side effect not run, document.activeElement === trigger
});
it('resolves true on confirm', async () => { /* … */ });
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web && npx vitest run src/lib/toast.test.tsx src/lib/confirm.test.tsx`
Expected: FAIL. The modules do not exist yet.

- [ ] **Step 3: Implement `lib/toast.ts` and `lib/confirm.tsx`, mount `ToastHost`, rewrite the import paths, delete the old files**

- [ ] **Step 4: Run the suite**

Run: `make web-lint web-test web-build`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git commit -am "refactor(web): move toasts and confirm onto Brix"
```

---

### Task 3: App frame — navigation, user menu, appearance, page header, error states, auth frame

**Files:**
- Modify: `web/src/ui/shell.tsx`
  - Brix `NavSidebar`/`NavSection`/`NavItem` with `to` and `onNavigate`, `aria-current` on the active route.
  - The admin-only section is still hidden for viewers.
  - The `Mark` and product name stay at the top. The hub version stays in the footer.
- Modify: `web/src/ui/user-menu.tsx` → Brix `UserMenu`. Its items: account and logout. It holds an `AppearancePicker` with `groups={['mode']}`, `themes={THEMES}` and `storagePrefix={APPEARANCE_PREFIX}`.
- Keep: `web/src/ui/language-select.tsx` (Hortix's own), restyled with Brix `Select`.
- Modify: the 15 importers of `ui/page-header.tsx` → Brix `PageHeader`.
- Delete: `ui/page-header.tsx`.
- Modify: `web/src/ui/route-error.tsx` and `web/src/ui/root-layout.tsx` → Brix `EmptyState`/`Callout`.
- Modify: `web/src/ui/auth-shell.tsx`. It stays local (Brix has no auth frame), rebuilt from Brix `Card`. Note it in the Brix gaps list (Task 8).
- Modify: `web/src/features/auth/*` only as the frame change requires.
- Test: extend `web/src/router.test.tsx` and the shell/user-menu tests.

**Interfaces:**
- Consumes: `APPEARANCE_PREFIX`, `THEMES` (Task 1); `useConfirm`, `useToast` (Task 2).
- Produces: `NAV` stays the single nav definition. Later tasks do not touch the frame.

- [ ] **Step 1: Write the failing tests**
```ts
it('marks the current page in the navigation', async () => { /* at /agents: link "Agents" has aria-current="page"; "Overview" does not */ });
it('navigates client-side without a full page load', async () => { /* click "Targets" → router location '/targets', no window.location assignment */ });
it('hides the admin section for a viewer', async () => { /* viewer session: no "Users", "Audit", "Encryption" links */ });
it('switches to light mode from the user menu and remembers it', async () => {
  // open user menu → choose light → html lacks .dark; localStorage 'hortix.mode' === 'light'
});
it('swaps the mark to its light variant in light mode', () => { /* … */ });
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web && npx vitest run src/router.test.tsx src/ui`
Expected: FAIL on the new assertions (old nav markup, no appearance control).

- [ ] **Step 3: Implement the frame changes**

Swap the mark by mode: `brand.mjs` also copies `brand/logo/hortix-mark-light.svg` → `web/src/brand/hortix-mark-light.svg`, and `ui/mark.tsx` renders both with `dark:hidden`/`hidden dark:block`.

- [ ] **Step 4: Run the gates including e2e**

Run: `make web-lint web-test web-build web-e2e`
Expected: PASS. Update e2e locators that relied on the old nav markup to roles.

- [ ] **Step 5: Commit**

```bash
git commit -am "feat(web): build the app frame from Brix navigation and user menu"
```

---

### Task 4: Display primitives — buttons, badges, status, time, copy

**Files:**
- Modify: all importers of `ui/button.tsx` (34), `ui/buttonStyles.ts` (1), `ui/badge.tsx` (15), `ui/age.tsx` (14), `ui/copy.tsx` (4), and `ui/status.tsx` (9).
- Delete: `ui/button.tsx`, `ui/buttonStyles.ts`, `ui/badge.tsx`, `ui/age.tsx`, `ui/copy.tsx`, and their tests. Test behaviour that still matters moves to the callers' tests.
- Modify: `web/src/ui/status.tsx`
  - `RUN_HEALTH`, `RESTORE_HEALTH`, `Health` and the label lookup stay.
  - `StatusBadge`, `RunStatusBadge` and `RestoreStateBadge` render Brix `Badge` with a state tone: ok→`success`, warning→`warning`, failed→`danger`/destructive tone, unknown→neutral. Use Brix's own `StateTone` names.
- Modify: `web/src/ui/managed-badge.tsx`. It stays local, as a domain piece: Brix `Badge` plus `Tooltip`.
- Test: `web/src/ui/StatusBadge.test.tsx` (extend), and caller tests as touched.

Mapping:
- `Button variant` → Brix `variant`: default→`default`, secondary→`outline`, danger→`destructive`, ghost→`ghost`. `busy` → `loading`.
- `Age` → `RelativeTime` with the Hortix language as `locale`. Keep the absolute time as its title, as `Age` did.
- `Copy` → `CopyButton`/`CopyField`.

- [ ] **Step 1: Write the failing tests**
```ts
it.each([
  ['ok', 'success'], ['warning', 'warning'], ['failed', /danger|destructive/], ['unknown', /neutral|muted/],
])('renders health %s with the %s tone and never the brand tone', (health, tone) => { /* data-tone / class from Brix Badge */ });
it('shows a busy Run now button as loading and disabled', () => { /* RunNowButton pending → aria-busy, disabled */ });
it('shows relative time in German with the absolute time as title', () => { /* lang de → "vor 5 Minuten", title = formatted absolute */ });
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web && npx vitest run src/ui/StatusBadge.test.tsx src/features/jobs`
Expected: FAIL on the tone, busy and locale assertions.

- [ ] **Step 3: Swap every import site and delete the old files**

- [ ] **Step 4: Run the suite**

Run: `make web-lint web-test web-build`
Expected: PASS. Also run `grep -rn "ui/button\|ui/badge\|ui/age\|ui/copy\|buttonStyles" web/src`, which must print nothing.

- [ ] **Step 5: Commit**

```bash
git commit -am "refactor(web): use Brix buttons, badges, relative time and copy"
```

---

### Task 5: Forms — fields, secret field, error banner

**Files:**
- Modify: all importers of `ui/field.tsx` (20), `ui/secret-field.tsx` (5), `ui/error-banner.tsx` (29) and `ui/errorText.ts` (4). These are the forms in credentials, targets, policies, notifications, users, account, agents (rename, enroll) and auth, plus every page that shows an inline error.
- Delete: `ui/field.tsx`.
- Modify: `web/src/ui/secret-field.tsx`. It stays local (no Brix match), built on Brix `FormField` + `Input` with a reveal `Button`. Gap noted for Task 8.
- Modify: `web/src/ui/error-banner.tsx`. It renders a Brix `Callout`, error tone, keeping `role="alert"`. Its body keeps the in-use refs rendered as router links (`api/refs.ts`). It stays local because of that domain rendering.
- Keep: `ui/errorText.ts` (pure mapping, no UI).
- Test: `web/src/ui/error-banner.test.tsx` (extend), and form tests in the features as touched.

Mapping: react-hook-form fields → Brix `FormField` (label, hint, error slot) wrapping `Input`/`Textarea`/`Select`/`Checkbox`/`Switch`. The field error stays linked via `aria-describedby`/`aria-invalid`.

- [ ] **Step 1: Write the failing tests**
```ts
it('links a field error to its input', async () => {
  // TargetForm: submit empty → input "Name" has aria-invalid="true" and its description contains the error text
});
it('renders an in-use problem with links to the referencing items', () => { /* 409 with refs → role=alert, links to /policies/... */ });
it('never shows a secret until revealed and never writes it to storage', async () => {
  // SecretField: type value → input type=password; click reveal → type=text; storage empty (test/secrets.ts helper)
});
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web && npx vitest run src/ui src/features/targets src/features/credentials`
Expected: FAIL on the Brix-specific structure. Behaviour assertions that already pass are fine; the new structure assertions must fail.

- [ ] **Step 3: Swap every form and error site, delete `ui/field.tsx`**

- [ ] **Step 4: Run the suite**

Run: `make web-lint web-test web-build`
Expected: PASS. Also run `grep -rn "ui/field'" web/src`, which must print nothing.

- [ ] **Step 5: Commit**

```bash
git commit -am "refactor(web): build forms and error states from Brix fields and callouts"
```

---

### Task 6: Tables and dialogs

**Files:**
- Modify: all importers of `ui/table.tsx` (15). They use Brix `Table`/`TableHeader`/`TableBody`/`TableRow`/`TableHead`/`TableCell`/`TableEmpty`. Use `DataTable` only where the list already sorts (the jobs table via `sortJobs.ts`), keeping that sort order.
- Modify: all importers of `ui/dialog.tsx` (10). They use Brix `Dialog`. This covers the enroll, TOTP, reveal, rename and form dialogs.
- Modify: `ui/delete-dialog.tsx` (5 users). It stays local as the typed-confirm delete: Brix `Dialog` + `Input`. The delete button stays disabled until the typed name matches. It shows the in-use refs via `ErrorBanner`. Gap noted for Task 8.
- Modify: `ui/duplicate-dialog.tsx` (3 users) → Brix `Dialog` + `FormField`.
- Modify: `ui/ref-list.tsx` (4). It stays as a domain list of router links, styled with Brix tokens.
- Delete: `ui/table.tsx`, `ui/dialog.tsx`, the jsdom `<dialog>` shim in `test/setup.ts` if nothing needs it any more, and the old tests.
- Test: `web/src/ui/delete-dialog.test.tsx` (new or extended), and table/dialog caller tests.

- [ ] **Step 1: Write the failing tests**
```ts
it('keeps delete disabled until the exact name is typed', async () => { /* type "shop " → disabled; "shop" → enabled; Escape → closed, nothing deleted */ });
it('traps focus in a dialog and returns it to the opener', async () => { /* EnrollDialog open → Tab cycles inside; Escape → focus on "Enroll agent" */ });
it('shows the empty-table text when there are no targets', () => { /* TableEmpty with t('targets.empty') */ });
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web && npx vitest run src/ui src/features/targets src/features/agents`
Expected: FAIL on the new assertions.

- [ ] **Step 3: Swap every table and dialog, delete the old files**

- [ ] **Step 4: Run the gates including e2e**

Run: `make web-lint web-test web-build web-e2e`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git commit -am "refactor(web): use Brix tables and dialogs"
```

---

### Task 7: Area compositions — overview, job, agent, restores

**Files:**
- Modify: `features/overview/OverviewPage.tsx`. Counters → Brix `StatTile`/`StatSummary`, with status tones from `ui/status.tsx`.
- Modify: `features/jobs/JobPage.tsx`, `PolicyCard.tsx` and `RunDetail.tsx`, plus `features/agents/AgentPage.tsx`. Key/value blocks → Brix `DescriptionList`. Cards → Brix `Card`/`Section`.
- Modify: `features/restores/RestoreWizard.tsx`. Step indicator → Brix `Stepper`: archive, selection, target, confirm, with the current step marked.
- Modify: `features/restores/ArchiveStep.tsx`. The archive select gets a visible placeholder ("Choose an archive" / "Archiv wählen", new i18n key `restores.wizard.archivePlaceholder`). The demo showed an empty first option.
- Modify: `features/restores/RestorePage.tsx`. Progress steps → Brix `Timeline`/`TimelineEntry`. `RestoresCard.tsx` and `ArchivesCard.tsx` → Brix `Card` + `Table`.
- Test: the existing restore, overview and job tests, extended.

**Interfaces:**
- Consumes: the status tone mapping (Task 4), `ErrorBanner` (Task 5), and table/dialog usage (Task 6).

- [ ] **Step 1: Write the failing tests**
```ts
it('marks the current wizard step', async () => { /* on selection step: Stepper item "Selection" aria-current="step"; "Archive" complete */ });
it('shows a placeholder in the archive select', () => { /* option text "Choose an archive" (en) / "Archiv wählen" (de) */ });
it('leaves no key material in storage after a full wizard run', async () => {
  // run the wizard with a key via test/restoreWizard.ts; then every key in localStorage/sessionStorage startsWith('hortix.') and no value contains the key
});
it('lists restore steps in order on the restore page', () => { /* Timeline entries in step order with their states */ });
it('shows overview counters as stat tiles with status tones', () => { /* failed jobs tile has destructive tone when > 0 */ });
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web && npx vitest run src/features/restores src/features/overview src/features/jobs`
Expected: FAIL on the new assertions.

- [ ] **Step 3: Implement the compositions and the i18n key in en and de**

- [ ] **Step 4: Run the suite**

Run: `make web-lint web-test web-build`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git commit -am "feat(web): compose overview, job, agent and restore pages from Brix"
```

---

### Task 8: Cleanup, docs and final verification

**Files:**
- Delete: any file in `web/src/ui/` that is no longer imported.
  - Expected to remain: `auth-shell.tsx`, `error-banner.tsx`, `errorText.ts`, `language-select.tsx`, `managed-badge.tsx`, `mark.tsx`, `ref-list.tsx`, `root-layout.tsx`, `route-error.tsx`, `secret-field.tsx`, `shell.tsx`, `status.tsx`, `user-menu.tsx`, `delete-dialog.tsx`, `duplicate-dialog.tsx`, and their tests.
  - A remaining file must import from `@noix-dev/brix-react` and must not re-export a Brix component.
- Modify: `CLAUDE.md`, the "Web UI" paragraph. The SPA builds on Brix (`@noix-dev/brix-react`) with the Hortix theme from `brand/brix-theme.css`. `web/src/ui/` holds only Hortix's own pieces.
- Modify: `docs/development.md`, the web section. It covers the theme, the theme check, appearance storage keys, and the "one CSS file" rule.
- Modify: `docs/plans/2026-12-08-hortix-plan-2-followups.md`. Add a "From the Brix UI move" section listing the Brix gaps: auth frame, typed-confirm delete dialog, secret field with reveal, and any other gap found.
- Test: `web/src/ui/noWrappers.test.ts`.

- [ ] **Step 1: Write the failing test**
```ts
it('re-exports no Brix component from web/src/ui', () => {
  // for each file in src/ui (non-test): source has no /export \{[^}]*\} from '@noix-dev\/brix-react'/ and no `export const X = BrixComponent`
});
it('keeps the legacy colour utilities out of the app', () => {
  // no match for /\b(bg|text|border)-(ink|surface|text|accent|ok|warn|fail|unknown)\b/ in src/**/*.tsx
});
```

- [ ] **Step 2: Run it**

Run: `cd web && npx vitest run src/ui/noWrappers.test.ts`
Expected: FAIL if anything is left over, otherwise PASS. Either way, fix what it finds.

- [ ] **Step 3: Delete the leftovers, update the docs**

- [ ] **Step 4: Run every gate**

Run: `make lint test web-lint web-test web-build web-e2e build`
Expected: all green. Then start the demo stack (scratchpad `demo/`, `hortix:dev` rebuilt with `make image`). Take the nine screenshots again in dark, plus overview and wizard in light, and attach their paths to the report.

- [ ] **Step 5: Commit**

```bash
git commit -am "docs: describe the Brix-based web UI and list the Brix gaps"
```
