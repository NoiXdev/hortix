# Hortix Plan 3 — Web UI Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give the hub its browser UI. It covers first-run setup, login with optional TOTP, an overview of all hosts and jobs, host and job pages with run history and "run now", and management of targets, policies, credentials, agents, users and the encryption key, plus the audit log. The UI is in English and German and ships inside the single `hortix` binary.

**Architecture:**
- **SPA.** A React single-page app lives in `web/`. It is built by Vite into `web/dist` and copied into `internal/web/dist`, which is embedded with `go:embed`. The hub serves it from every non-API path, and the API stays at `/api/v1`.
- **API types.** TypeScript types are generated from the hub's own OpenAPI document (`hortix openapi`) with `openapi-typescript`, and the SPA calls the API through `openapi-fetch`.
- **Backend changes.** Only what the pages need and Plan 2 lacks:
  - the agent's time zone, so the hub can show the next run;
  - job health and last success;
  - target latest sizes;
  - agent detail and rename;
  - user management;
  - TOTP;
  - the hub URL for the enrollment snippet.
- **Live data** comes from polling with TanStack Query. There is no SSE or websocket.

**Tech Stack:**
- **Go side:** Go 1.27 plus `github.com/pquerna/otp` v1.5.0 (TOTP, the same as Pulsix).
- **Web side:** Node 26, with the libraries and major versions from `~/_dev/pulsix/web/package.json`, pinned to exact versions with a committed `package-lock.json`:
  - React 19 and TypeScript, built with Vite and `@vitejs/plugin-react`;
  - Tailwind CSS 4 via `@tailwindcss/vite`;
  - `@tanstack/react-router` and `@tanstack/react-query`;
  - `openapi-fetch` with `openapi-typescript`;
  - `react-hook-form`, `zod` and `@hookform/resolvers`;
  - `lucide-react` and `qrcode.react`;
  - `@fontsource/inter` and `@fontsource/jetbrains-mono`;
  - Vitest, Testing Library and jsdom for unit tests;
  - Playwright and `otplib` for end-to-end tests;
  - ESLint.
- Nothing else without a line in the task report saying why.

**Spec:** `docs/specs/2026-12-08-hortix-design.md`. This plan covers:
- §8 pages: Overview, Host detail, Job detail (without restore), Targets, Policies, Agents, Users, Encryption key, Audit log;
- §8 auth: setup screen, optional TOTP;
- §8 languages and status colours;
- §11 UI type and brand;
- §12 SPA testing (Vitest, a few Playwright flows).

**Pattern source:** `~/_dev/pulsix`. Copy and adapt; never import.
- `internal/web/embed.go`: the SPA handler and its request rules.
- `web/scripts/api-gen.sh`, `web/src/api/client.ts`.
- `web/src/i18n/*`: typed catalogues per area, English as source and fallback.
- `web/src/ui/*`: shell, dialog, confirm, toast, table, field and badge components. Take only what a task needs.
- `internal/auth/second_factor.go`: TOTP verification.
- `web/src/features/account/TotpDialog.tsx`.

**Plan series:**
- Plan 1 (done): agent core CLI.
- Plan 2 (done): hub core and agent mode.
- **Plan 3 (this): web UI.**
- Plan 4: rsync, notifications, missed runs, `/metrics`, and a Notifications page.
- Plan 5: restore from the UI, archive listing per target.
- Plan 6: docs, website, v1.0.

## Global Constraints

- **Commits:** everything in English. Conventional Commits with a footer naming the authoring model. Follow CLAUDE.md:
  - no `init()` and no package-level mutable state;
  - an injected clock;
  - wrapped errors;
  - table-driven tests;
  - about 400 lines per file is the split signal, and this also applies to `.ts`/`.tsx` files.
- **Build:** the binary stays `CGO_ENABLED=0`.
  - `go build ./...` must work without Node. `internal/web/dist/index.html` is a committed placeholder.
  - `make build` and the Docker image build the real SPA first.
  - The generated `web/src/api/schema.d.ts` is committed, and CI fails when it is stale.
- **Routing:**
  - The API stays under `/api/v1`, with OpenAPI at `/api/openapi.json`.
  - The SPA uses history-mode routes without a base path.
  - `/api` and anything under `/api/` never return the SPA.
- **Languages:**
  - English (`en`) and German (`de`). Every user-visible string comes from the catalogue, and `en` is the fallback.
  - The initial language is the stored choice (`localStorage` key `hortix.lang`), else the browser's `de*`/`en*`, else `en`.
  - A unit test fails when `de` lacks a key that `en` has.
- **Status colours:** use only these tokens from `brand/tokens.css`. Gold `#FFB020` is the brand accent and is never used as a status colour.
  - ok `--hx-ok` `#34D399`
  - warning `--hx-warn` `#FB923C`
  - failed `--hx-fail` `#F87171`
  - unknown `--hx-unknown` `#6B7280`
- **Brand:**
  - The design is dark-first, with the colours from `brand/tokens.css`.
  - Inter is the font for copy, JetBrains Mono for ids, values, sizes, cron expressions and timestamps.
  - The mark comes from `brand/logo/hortix-mark.svg` and the favicon set from `brand/favicon/`.
  - Fonts are self-hosted through `@fontsource`.
- **No external requests:**
  - The SPA loads nothing from other origins.
  - SPA responses carry `Content-Security-Policy: default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'`.
  - SPA responses also carry `X-Content-Type-Options: nosniff` and `Referrer-Policy: same-origin`.
- **Roles:**
  - `viewer` sees every read page but no mutating control. Those controls are not rendered, not just disabled.
  - The users, audit and encryption-reveal pages are admin-only, and the navigation hides them for viewers.
  - The server stays the authority: every API route keeps its Plan 2 role.
- **Managed resources:**
  - Config-managed targets, policies, credentials and users show a "managed by config" badge with the file path.
  - They offer no edit, rename or delete, only duplicate where the API allows it.
  - Items removed from the config but still in use show "removed from config, still in use".
- **Secrets are write-only in forms:**
  - Inputs are never prefilled.
  - A stored secret shows the "set" state with an empty field, and an empty field on save keeps it.
  - Enrollment tokens and the hub private key are shown once, in a dialog. They are kept only in that dialog's component state and never written to the query cache, `localStorage` or the URL.
- **Polling:** overview, host and job pages refetch every 15 s while visible. Other pages fetch on mount and after mutations. Nothing uses SSE or websockets.
- **Times:** shown in the browser's zone as a relative age ("3 h ago"), with the absolute ISO timestamp in a `title`/tooltip. Sizes use binary units (KiB, MiB, GiB).
- **Errors:**
  - API problem JSON (`detail`, plus `refs` on in-use 409s) is shown in a toast or inline.
  - A 401 on any request after login sends the user to `/login?next=<path>`.
  - The SPA never retries a mutation automatically.
- **Not in this plan:**
  - restore wizard and archive listing (Plan 5);
  - notifications page, missed-run status and `/metrics` (Plan 4);
  - OIDC;
  - recovery codes (the TOTP fallback is the admin reset and the CLI reset in Task 5).

## Review Focus

1. **The session ends while a page is open** (12 h idle, logout in another tab, user disabled). The next request sends the user to login exactly once, without a redirect loop, and returns them to the page they were on. Tested in Task 6 (`TestSessionExpiryRedirectsOnce`).
2. **Hub or agent unreachable.**
   - A failed refetch keeps the last data on screen with an error banner, instead of blanking the page.
   - Run-now on an offline agent shows "agent offline" (409).
   - Run-now with unknown delivery shows "request sent, delivery unknown" (504).
   - Tested in Tasks 7 and 8.
3. **Deleting or editing something the hub refuses** (managed item, in-use item, last admin). The user sees why: the file path, or the list of referencing items, as clickable links where they are pages. The form keeps its input. Tested in Tasks 4, 9 and 11.
4. **One-time secrets.** The enrollment token and the hub private key are shown once, can be copied, and are gone after the dialog closes: not in the query cache, `localStorage` or history. Reopening the dialog does not show them again. Tested in Tasks 10 and 11.
5. **Locked out by TOTP.** A user who lost their authenticator can be reset by another admin. When the only admin is locked out, `hortix user reset-totp <username>` on the hub host fixes it. Tested in Task 5.

---

### Task 1: SPA scaffold, embedding and build pipeline

**Files:**
- Create:
  - `internal/web/{embed.go,embed_test.go}` and `internal/web/dist/index.html` (placeholder);
  - `internal/cli/openapi.go` and its test;
  - `web/` (Vite + React + TS + Tailwind scaffold): `package.json`, `package-lock.json`, `vite.config.ts`, `vitest.config.ts`, `tsconfig.json`, `eslint.config.js`, `index.html`, `src/main.tsx`, `src/App.tsx`, `src/styles/index.css`, `scripts/api-gen.sh`, `src/api/schema.d.ts` (generated).
- Modify:
  - `internal/api/api.go`: mount the SPA handler as the router's NotFound handler.
  - `Makefile`: targets `web-build`, `web-test`, `web-lint`, `api-gen`; `build` depends on `web-build`.
  - `Dockerfile`: add a `node:26-alpine` stage that builds `web/`; the Go stage copies `web/dist` into `internal/web/dist`.
  - `.github/workflows/ci.yml`: add a `web` job with Node 26 running `npm ci`, `npm run lint`, `npm test`, `npm run build`, `bash scripts/api-gen.sh && git diff --exit-code src/api/schema.d.ts`.
  - `.gitignore`: ignore `web/node_modules`, `web/dist` and `web/.tmp`, but keep `internal/web/dist/index.html` tracked.
  - `CLAUDE.md`: add the web commands and the `internal/web` and `web/` lines to the package map.

**Interfaces:**
- Produces:
  - `web.Handler() http.Handler` and `web.HandlerFS(fsys fs.FS) http.Handler`, with Pulsix's request rules.
  - `hortix openapi` writes the OpenAPI JSON to stdout. It builds `api.New` with nil-safe dependencies; this needs no store.
  - `npm run api:gen` regenerates the schema.
  - `src/main.tsx` renders `<App/>`, which is a placeholder page showing the mark and the version from `/api/v1/status`.

- [ ] **Step 1: Write failing Go tests.** `TestSPAHandler` is a table over an `fstest.MapFS` containing `index.html` and `assets/app-abc.js`:
  - `/` → 200 index;
  - `/agents/x` → 200 index;
  - `/assets/app-abc.js` → 200 JS;
  - `/assets/missing.js` → 404;
  - `/favicon-missing.png` → 404;
  - `/api` and `/api/v1/nope` → 404;
  - `POST /` → 405;
  - `/assets/` → 404, with no directory listing;
  - every 200 carries the CSP, nosniff and Referrer-Policy headers from Global Constraints;
  - `index.html` is served with `Cache-Control: no-cache`, and `/assets/*` with `Cache-Control: public, max-age=31536000, immutable`.

  `TestOpenAPICommand`: the output parses as JSON and contains the path `/api/v1/agents`.
- [ ] **Step 2: Run them.** `go test ./internal/web/... ./internal/cli/... -run 'SPA|OpenAPI'`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** the handler and command. Wire the handler into `api.New` so that `/api/v1/*` keeps working and every other GET path falls to the SPA.
- [ ] **Step 4: Scaffold `web/`.**
  - Tailwind 4 reads the colours from `brand/tokens.css`, copied into `src/styles/tokens.css` by a `prebuild` script; do not hand-copy values.
  - Copy the favicons from `brand/favicon/` into `web/public/` the same way.
  - A smoke Vitest test, `App.test.tsx`, renders the app with a mocked status response and finds the version text.
- [ ] **Step 5: Run** `make lint test web-lint web-test build && make image`, then `docker run --rm -p 18080:8080 -e HORTIX_SECRET_KEY=$(openssl rand -hex 32) hortix:dev hub` together with `curl -s localhost:18080/ | grep -q '<div id="root">'`. Expected: all PASS.
- [ ] **Step 6: Commit**: `build(web): add the embedded web UI scaffold and build pipeline`.

### Task 2: Agent time zone, next run, job health, target sizes

**Files:**
- Create: `internal/schedule/{schedule.go,schedule_test.go}`, `internal/store/migrations/00008_agent_timezone.sql`.
- Modify:
  - `proto/hortix/agent/v1/agent.proto` (regenerate);
  - `internal/agent/session.go` and `inventory.go`: send the time zone;
  - `internal/hub/inventory.go`: store it;
  - `internal/catalog/jobs.go`;
  - `internal/runs/runs.go`;
  - `internal/api/{jobs.go,targets.go,policies.go,runs.go}` and their tests;
  - `docs/plans/2026-12-08-hortix-plan-2-followups.md`: strike what this fixes.

**Interfaces:**
- Produces:
  - `Inventory.timezone` (string, field 3): the agent's effective zone, meaning the policy zone if it is non-empty, else `agent.timezone`. Stored in the new column `agents.timezone TEXT NOT NULL DEFAULT ''`.
  - `schedule.Next(expr, tz string, after time.Time) (time.Time, error)` parses with `cron.ParseStandard` and evaluates in `tz`. An empty `tz` means UTC. An unknown zone or a bad expression is an error.
  - `runs.LastSuccessPerJob(ctx) (map[JobKey]time.Time, error)`.
  - Job view fields:
    - `effective_policy` is `{id, name, schedule, is_default}`, or null when no policy applies.
    - `next_run_at` is null when there is no effective policy, the agent's zone is unknown or invalid, or the job is not present.
    - `last_success_at` is the newest run with status `ok` or `partial`, or null.
    - `health` is one of `ok|warning|failed|unknown`:
      - `unknown`: no final run yet, or the agent is revoked;
      - `failed`: the last final run failed;
      - `warning`: the last final run is `partial` or `skipped_busy`, or the job has label problems;
      - `ok`: none of the above apply.
  - The target view gets `latest_size_bytes`: the sum, over present jobs of non-revoked agents, of the `size_bytes` of each job's newest run whose outcome for that target has `uploaded=true`.
  - The policy view's retention fields lose `omitempty`, so `0` is serialized.
  - In the job view, `members` and, in the run view, `result` become always present (empty array, or null with `nullable:"true"`), so the generated types are accurate.

- [ ] **Step 1: Write the failing tests.**
  - `TestScheduleNext` is a table: `0 3 * * *` in `Europe/Berlin` after `2026-07-01T00:00Z` → `2026-07-01T01:00Z`; the same in January → `02:00Z`; `""` zone → UTC; `Mars/Base` → error; `61 * * * *` → error.
  - `TestInventoryStoresTimezone` (hub).
  - `TestSessionSendsTimezone` (agent).
  - `TestJobHealth` is a table over the four rules above.
  - `TestJobNextRun` covers default policy, explicit assignment, unknown zone → null, and absent job → null.
  - `TestTargetLatestSize`: two jobs and two targets, with one failed upload excluded.
  - `TestPolicyZeroRetentionSerialized`.
  - `TestLastPerJobUsesIndex` runs `EXPLAIN QUERY PLAN` for `LastPerJob` and `LastSuccessPerJob` and asserts no `SCAN runs` without an index.
- [ ] **Step 2: Run them** and watch them fail for the right reason.
- [ ] **Step 3: Implement.** Add an index migration in the same `00008` file if the query plan needs one. Run `make proto-gen`.
- [ ] **Step 4: Run** `make proto-lint lint test`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(hub): report agent time zones and expose next run, job health and target sizes`.

### Task 3: Agent detail, rename, orphans and enrollment hub URL

**Files:**
- Modify:
  - `internal/catalog/jobs.go`: add `Orphans(ctx, agentID)`;
  - `internal/enroll/service.go`: add `RenameAgent`;
  - `internal/api/agents.go` and tests, `internal/api/jobs.go` (the `agent` query filter);
  - `internal/hubserver` wiring: `PublicGRPCAddr`.

**Interfaces:**
- Produces:
  - `GET /agents/{id}` (viewer) → agent view plus `timezone`, `orphans: [problemView]` and `created_at`. Unknown → 404.
  - `PUT /agents/{id}` (admin), body `{name}`. The name is validated with `ca.CheckAgentName`; a revoked agent → 409; audit `agent.rename`.
  - `GET /jobs?agent=<id>`: an optional filter.
  - The token-create response gains `hub_url`: `hub.grpc_public_addr`, or `""` when unset (all-in-one without a public address).
  - `api.Deps.HubURL string`.

- [ ] **Step 1: Write the failing tests:**
  - `TestGetAgent`: online/offline, orphans, 404;
  - `TestRenameAgent`: ok, bad name 422, revoked 409, viewer 403, audit row;
  - `TestJobsFilterByAgent`;
  - `TestTokenIncludesHubURL`: set and unset.
- [ ] **Step 2: Run them** and confirm they fail.
- [ ] **Step 3: Implement.** Keep the access-level table and the OpenAPI completeness tests updated.
- [ ] **Step 4: Run** `make lint test` and `npm run api:gen`; commit the regenerated schema. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(api): add agent detail, rename and the hub address for enrollment`.

### Task 4: User management and own password

**Files:**
- Modify:
  - `internal/auth/users.go`: add `UpdateUser`, `DeleteUser`, `ChangePassword`;
  - `internal/api/users.go` (new) and tests;
  - `internal/api/session.go`.

**Interfaces:**
- Produces:
  - `GET /users` (admin) → `[{id, username, role, managed, disabled, created_at, totp_enabled}]`.
  - `POST /users` (admin) `{username, password, role}` → 201. Duplicate (any case) → 409. Bad username or short password → 422.
  - `PUT /users/{id}` (admin) `{role?, password?, disabled?}`. A password or role change, and disabling, revoke that user's sessions.
  - `DELETE /users/{id}` (admin) → 204, revoking sessions.
  - Errors:
    - a managed user → 409 `managed by config file <path>`;
    - removing, disabling or demoting the last enabled admin → 409 `the last admin cannot be removed`.
  - `PUT /session/password` (viewer and up) `{current, new}`: a wrong current password → 403. On success it revokes every other session of the user and keeps the current one.
  - Audit actions: `user.create`, `user.update`, `user.delete` and `session.password_change`. Details never contain passwords.
  - Every password check goes through the Plan 2 argon2 concurrency cap.

- [ ] **Step 1: Write the failing tests:**
  - `TestUsersCRUD`;
  - `TestManagedUserReadOnly`;
  - `TestLastAdminProtected`, a table: delete, disable, and demote of the only enabled admin give 409; with two admins, each of them succeeds;
  - `TestPasswordChangeRevokesOtherSessions`;
  - `TestUserSecretsNeverReturned`, which also extends the no-secrets sweep.
- [ ] **Step 2: Run them** and confirm they fail.
- [ ] **Step 3: Implement.** Add the routes to the access-level tests.
- [ ] **Step 4: Run** `make lint test` and `npm run api:gen`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(auth): manage users and change passwords through the API`.

### Task 5: Optional TOTP

**Files:**
- Create:
  - `internal/auth/totp.go` and its tests;
  - `internal/store/migrations/00009_totp.sql`;
  - `internal/cli/user.go` and its test.
- Modify:
  - `internal/api/session.go`, `internal/api/users.go` and tests;
  - `internal/hubserver`: give auth the secretbox.

**Interfaces:**
- **Schema:**
  - `users.totp_secret_sealed BLOB NULL`, sealed with AAD `user:<id>:totp`;
  - `users.totp_enabled_at INTEGER NULL`;
  - `users.totp_last_step INTEGER NOT NULL DEFAULT 0`, for replay protection;
  - table `login_challenges(id_sha256 BLOB PK, user_id FK ON DELETE CASCADE, expires_at INTEGER, attempts INTEGER)`.
- **TOTP parameters:** SHA1, 6 digits, 30 s period, skew ±1 step, issuer `Hortix`, label `<username>`. A code whose step is `<= totp_last_step` is rejected.
- **Login:**
  - `POST /session` for a TOTP user with a correct password returns 200 `{totp_required: true, challenge}` and sets no cookie.
  - `POST /session/totp {challenge, code}` → the session cookie as in a normal login.
  - A challenge is 32 random bytes, stored as its sha256. It is valid for 5 min, single use, and allows at most 5 attempts before it is deleted.
  - A wrong code → 401 `invalid code`.
- **Setup and disable:**
  - `POST /session/totp/setup` (viewer and up) → `{secret, otpauth_url}`. It stores a pending secret (sealed, `totp_enabled_at` NULL). Calling it again replaces the pending secret.
  - `POST /session/totp/confirm {code}` enables it.
  - `DELETE /session/totp {password}` disables it.
- **Admin reset:** `DELETE /users/{id}/totp` (admin) disables TOTP for another user.
- **Audit actions:** `session.totp_enable`, `session.totp_disable`, `user.totp_reset`, `session.login_failed` (code). Secrets and codes are never audited or logged.
- **CLI:** `hortix user reset-totp <username>` opens the hub store the way `token create` does and disables TOTP for that user. It prints `TOTP disabled for <username>`, and exits 1 with `user <username> not found` for an unknown user.

- [ ] **Step 1: Write the failing tests:**
  - `TestTOTPLoginFlow`: password, then code, then a session; without the code, no cookie.
  - `TestTOTPChallengeLimits`: expiry after 5 min with the injected clock, 5 wrong attempts, then the challenge is gone; reuse after success is rejected.
  - `TestTOTPReplayRejected`.
  - `TestTOTPSetupConfirmDisable`.
  - `TestAdminResetTOTP`.
  - `TestResetTOTPCommand`.
  - `TestTOTPSecretSealed`: the column never holds the base32 secret in plain text.
- [ ] **Step 2: Run them** and confirm they fail.
- [ ] **Step 3: Implement** with `github.com/pquerna/otp/totp`, following `~/_dev/pulsix/internal/auth/second_factor.go`.
- [ ] **Step 4: Run** `make lint test` and `npm run api:gen`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(auth): add optional TOTP with an admin and command-line reset`.

### Task 6: SPA foundation: shell, i18n, API client, auth pages

**Files:**
- Create:
  - `web/src/api/{client.ts,problem.ts}`;
  - `web/src/i18n/{I18nProvider.tsx,useT.ts,format.ts,en/*.ts,de/*.ts}`;
  - `web/src/lib/session.ts`;
  - `web/src/ui/{shell.tsx,badge.tsx,button.tsx,dialog.tsx,confirm.tsx,toast.tsx,table.tsx,field.tsx,status.tsx,mark.tsx,error-banner.tsx}`;
  - `web/src/router.tsx`;
  - `web/src/features/auth/{LoginPage.tsx,SetupPage.tsx}`;
  - tests next to each file.

**Interfaces:**
- Produces:
  - `api` (an `openapi-fetch` client typed by `schema.d.ts`).
  - `useT()`, which returns `t(key, vars?)`.
  - `formatAge(date, now)`, `formatBytes(n)`, `formatDateTime(date)`.
  - `<StatusBadge health="ok|warning|failed|unknown"/>`, which uses only the four status tokens.
  - `<Shell>`, with navigation in this order:
    - Overview, Agents, Targets, Policies, Credentials;
    - Users, Audit, Encryption key (these three admin-only);
    - Account.

    It also has a language switch, the user menu with logout, and the version.
  - `useSession()` → `{user, role, isAdmin}` from `GET /session`.
  - The route guard:
    - `GET /setup/status` with `needs_setup` → `/setup`;
    - no session → `/login?next=`;
    - viewer on an admin-only route → `/`.
  - Login handles the `totp_required` second step.
  - Setup takes the setup token, username, password and password repeat. The client checks the minimum of 10 characters; the server remains the authority.

- [ ] **Step 1: Write the failing tests:**
  - `catalogue.test.ts`: every `en` key exists in `de`, and no value is empty.
  - `format.test.ts`.
  - `StatusBadge.test.tsx`: each health value maps to its token, and gold is never used.
  - `LoginPage.test.tsx`: wrong password message; TOTP step; `next` redirect.
  - `SetupPage.test.tsx`.
  - `TestSessionExpiryRedirectsOnce` (`session.test.tsx`): two parallel requests that both get 401 cause exactly one navigation, to `/login?next=/agents`.
  - `router.test.tsx`: the viewer does not see admin nav items, and an admin route redirects.
- [ ] **Step 2: Run** `npm test` and confirm they fail.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `npm run lint && npm test && npm run build`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(web): add the app shell, translations, API client, login and setup`.

### Task 7: Overview and host pages

**Files:**
- Create: `web/src/features/overview/OverviewPage.tsx`, `web/src/features/agents/AgentPage.tsx` and their tests.

**Interfaces:**
- Consumes: `/agents`, `/jobs`, `/targets` (Task 2 fields), `GET /agents/{id}`, `/jobs?agent=`.
- **Overview:**
  - Summary tiles: agents online/total, jobs by health, and per target the `latest_size_bytes` labelled "size of latest backups".
  - A jobs table sorted with failed first, then warning, unknown and ok, and within a group by host then job. Columns: health, host, job, last run status and age, last success age, next run, policy name.
  - Offline hosts get an "offline" badge on their rows.
  - Rows link to the job page, and hosts link to the host page.
- **Host page:**
  - Name (admins can rename inline), id in mono, version, online state, last seen, time zone.
  - The orphans (label problems) list.
  - The jobs table, as on the overview but filtered to this host.
  - Admins get "Revoke" with a confirmation that names the host.
- **Empty state:** when there are no agents, a call to action pointing to the Agents page ("Add your first host").

- [ ] **Step 1: Write the failing tests:**
  - `OverviewPage.test.tsx`: sort order; status tokens; offline badge; empty state; refetch error keeps the old rows and shows the banner (Review Focus 2).
  - `AgentPage.test.tsx`: orphans listed; rename as admin; viewer sees neither rename nor revoke; revoke confirm text.
- [ ] **Step 2: Run** `npm test` and confirm they fail.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `npm run lint && npm test`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(web): add the overview and host pages`.

### Task 8: Job page and run detail

**Files:**
- Create: `web/src/features/jobs/{JobPage.tsx,RunList.tsx,RunDetail.tsx}` and their tests.

**Interfaces:**
- Consumes: `GET /jobs/{agent}/{job}`, `/runs?agent=&job=&cursor=`, `GET /runs/{id}`, `PUT /jobs/{agent}/{job}/policy`, `POST /jobs/{agent}/{job}/run`.
- **Job page:**
  - Header: health, host link and job name.
  - A policy card with schedule (mono), next run, targets and retention.
  - Admins get a policy select: "Default policy (<name>)" plus every policy.
  - A members table: service, container, what, credential.
  - Label problems.
  - The run list: started, trigger, status, duration, size. It shows 50 per page with a "Load more" button that follows `next_cursor`.
  - Admins get a "Run now" button.
- **Run detail** (a drawer or sub-route `/jobs/$agent/$job/runs/$id`):
  - status and timestamps;
  - steps with durations;
  - warnings, problems and the error;
  - per-target outcome (uploaded, deleted count, error);
  - archive name and size.
- **Run-now feedback:**
  - 202 → toast "Backup requested", and the run list refetches.
  - 409 agent offline → "Agent is offline".
  - 409 no policy → "No policy applies to this job".
  - 504 → "Request sent; delivery unknown".
  - A button spinner stops double submits.

- [ ] **Step 1: Write the failing tests:**
  - `JobPage.test.tsx`: policy card for default vs assigned; assigning a policy; the four run-now responses; viewer sees no select and no run button.
  - `RunList.test.tsx`: load more appends without duplicates across pages with equal timestamps.
  - `RunDetail.test.tsx`: partial run shows one failed target.
- [ ] **Step 2: Run** `npm test` and confirm they fail.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `npm run lint && npm test`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(web): add the job page with run history and run now`.

### Task 9: Targets and policies

**Files:**
- Create: `web/src/features/targets/*`, `web/src/features/policies/*` and their tests.

**Interfaces:**
- Consumes: the Plan 2 target and policy routes, including duplicate and set-default.
- **Lists:** name; type or schedule; latest size (targets); used by, with refs as links; default badge (policies); "managed by config" badge with the path; "removed from config, still in use".
- **Forms** (react-hook-form + zod) for create and edit:
  - Target S3 fields: endpoint, region, bucket, prefix, path-style, insecure, access key, secret key. The secrets are write-only per Global Constraints.
  - Policy fields: name, schedule (a cron input with a short format hint; an invalid expression shows the API's 422 message inline, with no client-side preview), targets as a multi-select, keep_last, keep_daily, keep_weekly, keep_monthly (integers ≥ 0).
- **Actions:**
  - rename (edit name);
  - duplicate (asks for a new name);
  - delete with confirm. A 409 in-use shows the `refs` list in the dialog.
  - set default (policies). A 409 while the file claims the default shows that message.

  Managed items show only duplicate.

- [ ] **Step 1: Write the failing tests:**
  - `TargetForm.test.tsx`: secrets empty on edit, "set" hint shown, empty secret omitted from the PUT body.
  - `TargetsPage.test.tsx`: managed row has only duplicate; in-use delete lists refs; viewer sees no actions.
  - `PolicyForm.test.tsx`: zero retention round-trips; at least one target required.
  - `PoliciesPage.test.tsx`: set default; the file-claims-default 409 message.
- [ ] **Step 2: Run** `npm test` and confirm they fail.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `npm run lint && npm test`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(web): manage targets and policies`.

### Task 10: Agents, credentials, encryption key, audit log, config reload

**Files:**
- Create: `web/src/features/{agents/AgentsPage.tsx,agents/EnrollDialog.tsx,credentials/*,encryption/EncryptionPage.tsx,audit/AuditPage.tsx,system/ReloadButton.tsx}` and their tests.

**Interfaces:**
- **Agents page:**
  - The list: name, id (mono), version, online, last seen, revoked.
  - Admins get "Add host", which opens `EnrollDialog`. It offers max uses (1–1000, default 1) and TTL (5m–720h, default 24h), then shows the token once with copy, plus this compose snippet:

    ```yaml
    services:
      hortix-agent:
        image: noixdev/hortix:<version from /status>
        command: agent
        restart: unless-stopped
        stop_grace_period: 2m
        hostname: <name>
        environment:
          HORTIX_HUB_URL: <hub_url>
          HORTIX_ENROLL_TOKEN: <token>
          HORTIX_AGENT_NAME: <name>
        volumes:
          - /var/run/docker.sock:/var/run/docker.sock
          - hortix-agent:/var/lib/hortix
    volumes:
      hortix-agent:
    ```

    An empty `hub_url` shows a notice to set `hub.grpc_public_addr`, and the placeholder `hub.example.com:8443`.
- **Credentials page:** id, user, password set, used by. Create, edit (password write-only) and delete, with the in-use refs on a 409.
- **Encryption page:**
  - The recipients list (mono, copy).
  - Admins get "Show hub private key". A warning dialog explains that it is shown once and must be stored offline. On confirm, the key is shown with copy.
  - A 410 "already shown" or "not kept" shows the matching message.
- **Audit page** (admin): time, actor, action, object and detail (collapsed JSON), with load more via the cursor.
- **ReloadButton** (admin, in the shell's user menu): `POST /config/reload`. Warnings show in a dialog list, and a 422 shows the error lines.

- [ ] **Step 1: Write the failing tests:**
  - `EnrollDialog.test.tsx`: the snippet contains the token and hub URL. After close and reopen, the token is gone and `queryClient.getQueryCache()` holds no entry containing it (Review Focus 4).
  - `EncryptionPage.test.tsx`: reveal once, then a 410 message; the key is not in the query cache after close.
  - `CredentialsPage.test.tsx`: in-use delete refs.
  - `AuditPage.test.tsx`: load more.
  - `ReloadButton.test.tsx`: warnings and the 422 lines.
- [ ] **Step 2: Run** `npm test` and confirm they fail.
- [ ] **Step 3: Implement.** One-time values go through `useMutation` with `gcTime: 0` and are held in component state only.
- [ ] **Step 4: Run** `npm run lint && npm test`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(web): add agents enrollment, credentials, encryption key, audit log and reload`.

### Task 11: Users and account

**Files:**
- Create: `web/src/features/users/*`, `web/src/features/account/{AccountPage.tsx,PasswordForm.tsx,TotpDialog.tsx}` and their tests.

**Interfaces:**
- **Users page** (admin):
  - The list: username, role, managed badge, disabled, TOTP enabled.
  - Create (username, password, role).
  - Edit role and password, disable or enable, delete with confirm, and reset TOTP.
  - Managed users are read-only.
  - The last-admin 409 shows its message.
- **Account page:**
  - Username and role.
  - Change password (current, new, repeat).
  - TOTP:
    - **Enable:** setup, then a QR code from `otpauth_url` via `qrcode.react`, plus the secret as text, then a code to confirm.
    - **Disable:** asks for the password.
  - Language choice, stored in `hortix.lang`.

- [ ] **Step 1: Write the failing tests:**
  - `UsersPage.test.tsx`: managed read-only; last-admin message; the form keeps its input on a 409 (Review Focus 3).
  - `PasswordForm.test.tsx`: wrong current password → message; repeat mismatch blocks submit.
  - `TotpDialog.test.tsx`: QR rendered; a wrong code keeps the dialog open; success refetches the session.
- [ ] **Step 2: Run** `npm test` and confirm they fail.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `npm run lint && npm test`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(web): add user management and the account page`.

### Task 12: Browser end-to-end flows and release wiring

**Files:**
- Create:
  - `web/playwright.config.ts`;
  - `web/e2e/{fixtures.ts,setup-login.spec.ts,manage.spec.ts,totp.spec.ts,viewer.spec.ts}`.
- Modify:
  - `Makefile`: add `web-e2e`;
  - `.github/workflows/ci.yml`: add a `web-e2e` job;
  - `deploy/compose/*.yml` comments: add one line on where the UI is;
  - `README.md` (technical): a dev section;
  - `docs/plans/2026-12-08-hortix-plan-2-followups.md`: strike what Plan 3 fixed.

**Interfaces:**
- **Fixture:** builds the binary once (`make build`), then starts `bin/hortix hub` per test file, with:
  - a temp `HORTIX_DATA_DIR` and a random `HORTIX_SECRET_KEY`;
  - `HORTIX_HUB_LISTEN=127.0.0.1:<free port>` and `HORTIX_HUB_GRPC_LISTEN=127.0.0.1:<free port>`;
  - `HORTIX_HUB_GRPC_PUBLIC_ADDR=hub.test:8443`.

  It reads the setup token from the hub's log. Docker is not needed.

  If an env name differs in `internal/config/env.go`, use the code's name.
- **Flows:**
  1. `setup-login.spec.ts`: setup with the logged token → overview empty state → logout → login → overview.
  2. `manage.spec.ts`: create an S3 target → create a policy using it → set it as default → the target shows "used by" the policy → deleting the target shows the in-use refs → "Add host" shows a snippet containing `hub.test:8443` → close and reopen: no token.
  3. `totp.spec.ts`: enable TOTP with a code from `otplib`, logout, then log in with password and code. A wrong code is refused.
  4. `viewer.spec.ts`: an admin creates a viewer. The viewer sees no "Add host", no target actions and no Users nav entry, and `/users` redirects to `/`.

- [ ] **Step 1: Write the four specs** and run `npm run e2e`. Expected: FAIL until the fixture exists.
- [ ] **Step 2: Implement** the fixture and the config.
- [ ] **Step 3: Run** `make lint test test-integration web-lint web-test build web-e2e && make image && make test-e2e`. Expected: all PASS. The Go e2e from Plan 2 must still pass with the SPA embedded.
- [ ] **Step 4: Commit**: `test(web): cover setup, management, TOTP and the viewer role in the browser`.
