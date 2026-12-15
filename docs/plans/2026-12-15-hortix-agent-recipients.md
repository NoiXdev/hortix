# Encryption Keys per Agent Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Each agent (host) can carry extra age recipients, set in the web interface or in the hub's config file by agent name, and every archive the agent makes is also encrypted to them.

**Architecture:** The hub already sends each agent `EffectivePolicy.recipients`, and every agent version encrypts to exactly that list. The catalog appends the agent's own keys (config keys matched by agent name, then keys added in the UI) when it builds the effective policy, so no proto change and no agent update is needed. The manifest records the recipient strings so the UI and `archive inspect` can show which keys open an archive.

**Tech Stack:** Go (catalog, store, config, api, agent, backup, archive, cli), SQLite migrations (goose), React SPA (Brix), noix-docs (Astro/Starlight).

**Spec:** `docs/specs/2026-12-15-hortix-agent-recipients-design.md`

## Global Constraints

- Backward compatible: no `encryption.agents` and no UI keys means exactly today's recipient list and today's policy revision for every agent.
- Per-host recipients (config `encryption.agents` and the web interface) must each be exactly one X25519 age recipient on one line, stored in canonical form; post-quantum keys are refused with "post-quantum keys cannot be combined with the hub's key; use an X25519 key (age1...)". `encryption.recipients` keeps its looser check. Every error names its field. (Amended after the rulings during execution; the spec is the current reference.)
- List order for an agent: hub recipient, global `encryption.recipients`, config keys of the agent (file order), UI keys (entered order); deduplicated, first occurrence wins.
- A config entry whose name matches more than one active (not revoked) agent applies to none of them; each match shows the problem text `encryption keys from the config file match more than one host named <name>; rename the hosts`.
- Only admins edit keys; viewers read them. Config keys cannot be removed in the UI ("managed by config").
- UI help text (en): "Archives of this host are encrypted to these keys as well as the hub's keys. Archives made before a change keep the keys they were made with." German equivalent in the de catalogue.
- Public copy (README, docs) names no implementation stack; real config keys are fine.
- Conventional Commits; footer `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Never push.

## Review Focus

1. A UI key that equals the hub key, a global key or a config key: it appears once in the list (Task 1 test `TestEffectiveAgentRecipientsDedup`).
2. Pasted keys with surrounding whitespace, blank lines or Windows line endings in the UI: trimmed, blanks dropped, anything else invalid gives 422 naming the entry (Task 3 test `TestPutAgentRecipientsInput`).
3. A revoked agent with the same name as an active one: it does not make the config entry ambiguous (Task 1 test `TestConfigAgentKeysMatch` row "revoked twin").
4. A rename that makes two active agents share a configured name: both lose the config keys and show the problem, and the push reaches both (Task 3 test `TestRenamePushesAll`).
5. An archive from before this feature: the UI and `archive inspect` say "not recorded" instead of an empty list (Task 2 and Task 4 tests).

---

### Task 1: Store, config and effective list

**Files:**
- Create: `internal/store/migrations/00020_agent_recipients.sql`
- Create: `internal/catalog/agent_recipients.go`, `internal/catalog/agent_recipients_test.go`
- Modify: `internal/config/config.go` (Encryption), `internal/config/validate.go`, `internal/config/validate_test.go` (or the existing validate test file)
- Modify: `internal/catalog/effective.go`, `internal/catalog/effective_test.go`, `internal/catalog/reconcile.go`, `internal/catalog/reconcile_test.go`

**Interfaces:**
- Produces:
  - `config.Encryption.Agents []config.AgentKeys`; `type AgentKeys struct { Name string \`yaml:"name"\`; Recipients []string \`yaml:"recipients"\` }`
  - `type AgentRecipients struct { HubWide []string; Config []string; Own []string; Problem string }`
  - `func (c *Catalog) AgentRecipients(ctx context.Context, agentID uuid.UUID) (AgentRecipients, error)`. HubWide is left empty here; the API fills it.
  - `func (c *Catalog) SetAgentRecipients(ctx context.Context, agentID uuid.UUID, recipients []string) error`. It replaces the UI keys, validates each one, and returns the catalog's invalid-input error type (the API maps it to 422).
  - `func ValidRecipient(s string) error` in package config, reused by catalog and API.
  - `Effective` appends the agent's config keys (when the name matches exactly one active agent) and its UI keys to the given recipients, deduplicated.

- [ ] **Step 1: Migration.** `agent_recipients(agent_id TEXT NOT NULL REFERENCES agents(id), recipient TEXT NOT NULL, position INTEGER NOT NULL, PRIMARY KEY(agent_id, recipient))`, plus `config_agent_recipients(name TEXT NOT NULL, recipient TEXT NOT NULL, position INTEGER NOT NULL, PRIMARY KEY(name, recipient))`. Goose up/down like the other migrations.
- [ ] **Step 2: Failing config tests** (table-driven):
  - valid entry;
  - `encryption.agents[0].name` empty → error on that field;
  - duplicate name → error on `encryption.agents[1].name`;
  - empty recipients → error on `encryption.agents[0].recipients`;
  - bad recipient → error on `encryption.agents[0].recipients[1]` containing "invalid age recipient".
- [ ] **Step 3:** Implement the config struct, `ValidRecipient` and the validation. Run `go test ./internal/config/`. It passes.
- [ ] **Step 4: Failing catalog tests:**
  - `TestConfigAgentKeysMatch`, with rows:
    - one active agent named `shop` → Config = file keys, Problem "";
    - none → nothing;
    - two active `shop` → Config empty and Problem equals the constraint text with `shop`;
    - "revoked twin" (one active, one revoked `shop`) → applies to the active one.
  - `TestEffectiveAgentRecipientsDedup`: hub `age1H`, global `age1G`, config `age1G` and `age1C`, UI `age1C` and `age1U` → `[age1H age1G age1C age1U]`.
  - `TestEffectiveUnchangedWithoutAgentKeys`: revision equals the revision computed before this change for the same fixture. Compute it from a fixture without keys, both before and after.
  - `TestSetAgentRecipientsInvalid`: names the entry.
  - `TestReconcileReplacesConfigAgentKeys`: a reload without the entry removes those keys.
- [ ] **Step 5:** Implement:
  - `Reconcile` replaces `config_agent_recipients` from `f.Encryption.Agents` in its transaction;
  - `fillEffective` appends the agent's keys;
  - `AgentRecipients` and `SetAgentRecipients`.

  Count only rows with `revoked_at IS NULL` for the name match. Run `go test -race ./internal/catalog/ ./internal/config/ ./internal/store/`. It passes.
- [ ] **Step 6:** Run `make lint test`. It is green. Then commit: `feat(catalog): encryption keys per agent`.

### Task 2: Record recipients in the manifest

**Files:**
- Modify: `internal/archive/manifest.go`, `internal/backup/runner.go` (Options, manifest build), `internal/agent/executor.go`, `internal/agent/restore.go` (safety archive), `internal/cli/common.go`, `internal/cli/archive.go` (inspect output), and their tests.

**Interfaces:**
- Produces:
  - `archive.Manifest.Recipients []string \`json:"recipients,omitempty"\``;
  - `backup.Options.RecipientLines []string`, which is written into the manifest as given. The executor passes `p.GetRecipients()`, the restore safety archive passes the same, and the CLI passes the config list.

- [ ] **Step 1: Failing tests:**
  - backup runner test: the manifest's `Recipients` equals `Options.RecipientLines`;
  - inspect test: it prints a `Recipients:` section listing them, `--json` includes `recipients`, and a manifest without the field prints `Recipients: not recorded`.
- [ ] **Step 2:** Implement and wire all three callers. Run `go test -race ./internal/archive/ ./internal/backup/ ./internal/agent/ ./internal/cli/`. It passes.
- [ ] **Step 3:** Run `make lint test`. It is green. Then commit: `feat(archive): record the recipients an archive is encrypted to`.

### Task 3: API and pushes

**Files:**
- Modify: `internal/api/agents.go` (and a new `internal/api/agent_recipients.go` if agents.go passes ~400 lines), `internal/api/agent_detail_test.go`, `internal/api/agents_test.go`; the hub wiring for pushes (`internal/hubserver/` where rename/revoke and the API deps are wired); `web/src/api/schema.d.ts` via `make api-gen`.

**Interfaces:**
- Consumes: Task 1's `AgentRecipients`, `SetAgentRecipients` and `ValidRecipient`; the hub-wide list from the existing recipients function (`hubKeys.Recipients`).
- Produces:
  - `GET /agents/{id}` returns `encryption: { hub_wide: string[], keys: [{ recipient: string, managed: bool }], problem: string }`. `keys` holds the config keys first (managed true), then the UI keys.
  - `PUT /agents/{id}/recipients` with body `{ recipients: string[] }` → 204. It is admin only, has its own OperationID `set-agent-recipients`, is audited as `agent.recipients` (detail: the list), and pushes the policy to that agent.
  - Rename and revoke push to all agents.

- [ ] **Step 1: Failing tests:**
  - `TestPutAgentRecipientsInput`, with rows:
    - `[" age1… \r", ""]` → stored `[age1…]`;
    - `["nope"]` → 422 naming `recipients[0]`.
  - Viewer → 403.
  - The GET shape shows managed and own keys and the problem.
  - A push is requested for the agent after PUT (fake pusher).
  - `TestRenamePushesAll`: a rename triggers push-all.
- [ ] **Step 2:** Implement. Run `make api-gen` and commit the regenerated schema. Run `go test -race ./internal/api/ ./internal/hubserver/`. It passes.
- [ ] **Step 3:** Run `make lint test`. It is green. Then commit: `feat(api): manage a host's encryption keys`.

### Task 4: Web interface

**Files:**
- Modify: `web/src/features/agents/AgentPage.tsx` (+ a new `EncryptionKeysCard.tsx` and its test), the archive/run detail that shows the manifest (find where `manifest` is rendered under `web/src/features/jobs` or `restores`), and the `web/src/i18n/{en,de}` catalogues.

**Interfaces:**
- Consumes: Task 3's API shape.

- [ ] **Step 1: Failing component tests:**
  - The card lists the hub-wide keys as read-only "All hosts".
  - Managed keys carry the "managed by config" mark and no remove button.
  - An admin can add a key (textarea, one per line) and remove an own key, and saving calls PUT with the own keys only.
  - A viewer sees no edit controls.
  - The problem text shows as a warning.
  - The help text from Global Constraints is shown.
  - The archive detail lists the recipients, or "not recorded".
- [ ] **Step 2:** Implement with Brix components directly (no wrappers; `web/src/ui/noWrappers.test.ts` must stay green), with en/de strings. Run `make web-lint web-test web-build`. All green.
- [ ] **Step 3:** Commit: `feat(web): encryption keys on the host page`.

### Task 5: End-to-end proof

**Files:**
- Modify or create: `e2e/agent_recipients_test.go` (tag `e2e`, use `e2e/hub_helpers_test.go`).

- [ ] **Step 1:** Write `TestAgentRecipientsE2E`:
  - hub with two agents A and B;
  - key KA set for A via the config file (`encryption.agents`), key KB for B via `PUT /agents/{id}/recipients`;
  - one backup each.

  Assertions:
  - identity KA decrypts A's archive and fails on B's;
  - KB decrypts B's archive and fails on A's;
  - the hub key decrypts both;
  - both manifests list their recipients.
- [ ] **Step 2:** Run `make test-e2e` (needs Docker; `DOCKER_HOST=unix://$HOME/.docker/run/docker.sock`). It passes.
- [ ] **Step 3:** Commit: `test(e2e): a host's key opens only its own archives`.

### Task 6: Docs

**Files:**
- Hortix: `README.md` (one feature-list line under the encryption or hub bullet), `internal/config` example config if one documents `encryption`.
- noix-docs: a new branch `docs/hortix-agent-keys` based on `docs/hortix`, in the worktree `/Users/noidee/_dev/noix-docs-hortix`. Never touch `/Users/noidee/_dev/noix-docs`. Pages to update:
  - `reference/configuration.md` (`encryption.agents`, with matching and ambiguity);
  - `guide/hosts-and-agents.md` (an "Encryption keys" section with the UI help text);
  - `guide/security.md` (per-customer keys: what a customer key opens and what it does not);
  - `guide/manual-restore.md` (open an archive with a host key).

- [ ] **Step 1:** Write the docs. Run `npm run check && npm test && npm run build` in the worktree. All green.
- [ ] **Step 2:** Commit each repo: `docs: encryption keys per host` (Hortix) and `docs(hortix): encryption keys per host` (noix-docs, on `docs/hortix-agent-keys`).
