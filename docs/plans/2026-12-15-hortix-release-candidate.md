# Hortix Release Candidate Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Everything needed for the owner to publish Hortix `v1.0.0-rc.1`: a release workflow and a working quick start in the Hortix repo, user docs in noix-docs and a project page on noix.dev, each on a branch, nothing live.

**Architecture:** Three repos, one branch each. Hortix calls the shared NoiXdev release workflow like Pulsix does. The docs and the website are content in the existing Astro sites, following each repo's `CLAUDE.md`. The owner runs the go-live checklist; no task merges, deploys, publishes or sets secrets.

**Tech Stack:** GitHub Actions (shared workflow `NoiXdev/github-workflows`), Docker Compose, Astro Starlight (noix-docs), Astro (noix.dev).

**Spec:** `docs/specs/2026-12-15-hortix-release-candidate-design.md` (owner approved the release candidate with "gerne rc machen", 2026-12-15).

## Global Constraints

- Version `1.0.0-rc.1`, tag `v1.0.0-rc.1`, image `noixdev/hortix:1.0.0-rc.1`, platforms `linux/amd64,linux/arm64`.
- `version.json` is `{"version": "0.0.0"}` before the release; `bump: major` + `prerelease_id: rc` yields `1.0.0-rc.1`.
- Compose image line: `image: ${HORTIX_IMAGE:-noixdev/hortix:1.0.0-rc.1}`. Nothing public pulls `latest`.
- Public copy (README, docs, website, release notes summary) names no implementation stack: no language or framework names. Naming what the user touches is fine (Docker, Docker Compose, S3, SFTP, MySQL/MariaDB, PostgreSQL, webhooks, Prometheus, age).
- Facts only: every statement checkable in the Hortix code/config at `main` (3466778 or later) or, for other products, on their own websites. No production-readiness claim; release-candidate status stated on README, docs introduction and website.
- The encryption-key story is in the quick start and the docs: without the hub's key (or the user's own age identity) archives cannot be restored; how to keep a copy.
- noix.dev: both languages, EN a natural rewrite, "du" in DE, short sentences, no superlatives. No `docs:` field until go-live; `repo:` and `download:` are fine, since the page goes live after the repo is public (go-live step 3 before 5).
- noix-docs: English; every page has `title`, one-sentence `description`, `sidebar.order`; build must pass (links validated).
- Work in git worktrees for noix-docs and noix.dev (the noix-docs checkout has someone's uncommitted changes on `main`; never touch them). Branches: Hortix `chore/release-candidate`, noix-docs `docs/hortix` off `origin/main`, noix.dev `feat/hortix` off `origin/main`.
- Commit per task, Conventional Commits, footer `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Never push, merge, deploy, change repo visibility, run the release or set secrets.
- Screenshots: from a demo hub, dark appearance, no secrets, no real host names, no setup tokens.

## Review Focus

1. A reader who copies the quick start verbatim on a clean host: every command works in order, the setup token is found where the docs say, the image tag resolves (after release) and the first backup lands in the target. Pinned by Task 2 step 4 (walk the README literally with `HORTIX_IMAGE=hortix:dev`).
2. A reader who lost the hub: can they restore an archive by hand with the docs alone? Pinned by Task 4 step 3 (do the manual restore from the docs' own commands against a demo archive).
3. A label, config key or env variable in the reference that does not exist in the code (or a real one missing). Pinned by Task 5 step 2 (diff the reference against the parser sources).
4. A claim on the website or in the docs that contradicts the other, or a tagline that differs between noix.dev EN and `products.ts`. Pinned by Task 6 step 3.
5. The audit fixes changed behaviour the docs describe (per-target agent logins, credentials handed only to listed jobs, safety archive placement, enrollment token revoked with the agent). Pinned by Task 4 step 2 and Task 5 step 2 (read those commits before writing the affected pages).

---

### Task 1: Release workflow and owner checklist (Hortix)

**Files:**
- Create: `.github/workflows/release.yml`
- Create: `docs/releasing.md`
- Modify: `version.json`, `CHANGELOG.md`, `CLAUDE.md` (Commands: one line pointing at `docs/releasing.md`)

**Interfaces:**
- Produces: workflow `release` with dispatch inputs `bump` (choice patch/minor/major, default `major`), `prerelease_id` (choice none/rc/beta/alpha, default `rc`), `dry_run` (boolean, default `true`); the go-live checklist in `docs/releasing.md` that Tasks 3 and 6 link to in their reports.

- [ ] **Step 1:** Branch `chore/release-candidate` off `main`.
- [ ] **Step 2: Write `.github/workflows/release.yml`** modelled on `~/_dev/pulsix/.github/workflows/release.yml`: same `run-name` shape (product Hortix), the `guard` job copied whole (main only; green `ci.yml` push run for `github.sha`; output `sha`), then one job `release` calling `NoiXdev/github-workflows/.github/workflows/create_docker_changelog_version_release.yaml@main` with `bump`, `prerelease_id` (`none` → empty), `dry_run`, `ref: needs.guard.outputs.sha`, `product_name: Hortix`, `platforms: linux/amd64,linux/arm64`, `version_file: version.json`, `dockerfile: Dockerfile`, `version_build_arg: VERSION`, `environment: release`, `secrets: inherit`, `permissions: contents: write`. No Pulsix-specific jobs (darwin agents, extra image). Top comment: why the guard exists and that credentials live only on the `release` environment.
- [ ] **Step 3: Verify:** `actionlint .github/workflows/release.yml` → no output. Check every input name against `/private/tmp/claude-501/s/529062470958/scratchpad/shared-release.yaml` (or `gh api repos/NoiXdev/github-workflows/contents/.github/workflows/create_docker_changelog_version_release.yaml`).
- [ ] **Step 4:** `version.json` → `{"version": "0.0.0"}`. Run the shared `compute-version` logic by hand (read `gh api repos/NoiXdev/github-workflows/contents/actions/compute-version/action.yml`) for current `0.0.0`, bump `major`, pre `rc` → must be `1.0.0-rc.1`; record the reasoning in the report. `make build && bin/hortix version` still works.
- [ ] **Step 5:** `CHANGELOG.md` → only the heading line `# Changelog` and one sentence that it is generated from the commits at each release. (The feature list moves to the README in Task 2.)
- [ ] **Step 6: Write `docs/releasing.md`** (internal doc): the go-live checklist from the spec, in its order, with the exact values: environment `release` with deployment rule `main`; secrets `DOCKERHUB_USERNAME`, `DOCKERHUB_TOKEN`; variables `DOCKERHUB_NAMESPACE=noixdev`, `DOCKERHUB_IMAGE=hortix` (check the names against the shared workflow, lines reading `vars.`/`secrets.`); optional `DISCORD_WEBHOOK_RELEASE_NOTIFICATION`; dry run then real run with `bump: major`, `prerelease_id: rc`; `docker pull noixdev/hortix:1.0.0-rc.1` and the quick start once; make repo public; merge/deploy noix-docs `docs/hortix`; then on noix.dev set the Logbuch date, `updated:` and `docs: https://docs.noix.dev/hortix/`, merge/deploy `feat/hortix`. Later candidates: `bump` is ignored while the id stays `rc` (→ `rc.2`); promotion to `1.0.0` with `prerelease_id: none`.
- [ ] **Step 7:** `make lint test` green; commit `ci: release workflow for release candidates` (with version.json, CHANGELOG, docs/releasing.md, CLAUDE.md).

### Task 2: Quick start that works with the candidate (Hortix)

**Files:**
- Modify: `deploy/compose/agent.yml`, `deploy/compose/all-in-one.yml`, `deploy/compose/example.yml`, `deploy/compose/hub.yml`, `README.md`, `docs/releasing.md` (one line: the release bumps the pin, see below)
- Test: a scratch directory outside the repo

**Interfaces:**
- Consumes: Task 1's `docs/releasing.md`.
- Produces: README sections the docs (Task 3) mirror: quick start = all-in-one compose. The compose pin is the one place the version lives besides `version.json`.

- [ ] **Step 1:** Every `image: noixdev/hortix:latest` → `image: ${HORTIX_IMAGE:-noixdev/hortix:1.0.0-rc.1}`. `grep -rn "hortix:latest" deploy README.md docs` → nothing. In `docs/releasing.md`, a step "before a new candidate, bump the pin in `deploy/compose/*.yml` and the docs" (the shared workflow does not touch these files).
- [ ] **Step 2: Rewrite `README.md`** (public copy, Global Constraints apply): what Hortix is (keep the three bullets), a "Release candidate" note (works, being tested, may change between candidates, not yet for your only copy of important data), "What it does" (the feature list removed from CHANGELOG in Task 1, rewritten for users), "Quick start" (download `deploy/compose/all-in-one.yml`, the required env/secret values it needs, `docker compose up -d`, find the setup token in the logs, open the setup page, create the admin, back up the hub's encryption key, label a first container, run it now), links: documentation `https://docs.noix.dev/hortix/` and project page `https://noix.dev/en/projects/hortix` (both go live in the checklist), image, contributing, licence. No stack names.
- [ ] **Step 3:** `make image` (→ `hortix:dev`).
- [ ] **Step 4: Walk the README literally** in a new scratch dir with `HORTIX_IMAGE=hortix:dev` and a MinIO or other S3 target the README tells the reader to provide (use a local MinIO container): every command in README order; the setup token appears in the logs as described; setup page reachable; a labelled container's backup run finishes and the archive exists in the bucket. Any step that needed something the README does not say is a README defect: fix the README and walk again. Record the transcript (secrets redacted) in the report. Tear the scratch stack down.
- [ ] **Step 5:** Commit `docs: quick start for the release candidate` (compose files, README, releasing.md).

### Task 3: Project page and Logbuch post (noix.dev)

**Files (in a worktree of `~/_dev/noix.dev`, branch `feat/hortix` off `origin/main`):**
- Create: `src/content/projects/de/hortix.md`, `src/content/projects/en/hortix.md`, `src/content/blog/de/hortix.md`, `src/content/blog/en/hortix.md`
- Modify: `astro.config.mjs` (`shortLinks`), `nginx/default.conf` (a `location = /hortix` block like `/pulsix`)

**Interfaces:**
- Consumes: Task 2's README (facts).
- Produces: the EN `tagline` string, copied verbatim into noix-docs `products.ts` in Task 4.

- [ ] **Step 1:** Read noix.dev `CLAUDE.md` and `docs/specs/2026-11-12-website-redesign.md` (copy rules), and `src/content/projects/en/pulsix.md` as the shape for a work-in-progress self-hosted product.
- [ ] **Step 2: Write both project pages** with every schema field (`src/content.config.ts`): `slug: hortix`, `status: wip`, `category: selfhosted`, `tagline` ≤ 70 chars, `summary` stating it is a release candidate, `audience`, `platforms` (user terms, e.g. "Docker", "Docker Compose", "S3", "SFTP"), `license: MIT`, `year: 2026`, `repo: https://github.com/NoiXdev/hortix`, `download: https://github.com/NoiXdev/hortix/releases`, **no `docs:`**, `updated:` today, `comparison` (columns from offen/docker-volume-backup, Backrest, Duplicati, borgmatic; keep only tools and rows you verified on the tool's own site; an "as of December 2026" note), `alternatives` with when-to-use, `faq` (is it ready; what it backs up; where backups go; encryption and keys; restore without Hortix; cost), `keywords` incl. "<alternative> alternative". Body: what it's about, honest status paragraph like Pulsix's.
- [ ] **Step 3: Logbuch post** DE + EN, same `slug: hortix`, `kind: launch`, `project: hortix`, `date: 2026-12-16` (placeholder; the owner sets the real date at go-live, say so in `docs/releasing.md` already), `description`, `tags`, `author: team`.
- [ ] **Step 4:** Short link `hortix` in `shortLinks` and the nginx block.
- [ ] **Step 5: Verify:** `npm ci && npm run check && npm run build` green; grep both languages' pages and posts for stack names (Go, React, TypeScript, Vite, Tailwind, SQLite, gRPC, protobuf, Brix) → none; tagline length ≤ 70.
- [ ] **Step 6:** Commit in the worktree `feat: Hortix project page and launch post`.

### Task 4: Docs: product setup, getting started, guide (noix-docs)

**Files (in a worktree of `~/_dev/noix-docs`, branch `docs/hortix` off `origin/main`):**
- Create: `src/content/docs/hortix/getting-started/{introduction,installation,first-backup}.md`, `src/content/docs/hortix/guide/{labels,storage-targets,policies-and-retention,hosts-and-agents,restore,manual-restore,config-as-code,notifications,users-and-roles,monitoring,security}.md`, screenshots under the path the repo uses for images (check an existing product)
- Modify: `astro.config.mjs` (topic "Hortix": groups "Getting started", "Guide", "Reference"), `src/data/products.ts` (entry as in the spec; `tagline` = Task 3's EN tagline verbatim; `runsOn` e.g. "Your own server with Docker · Docker hosts"; links to introduction, guide/labels, reference/labels; repo; `site: ${SITE}/en/projects/hortix`)

**Interfaces:**
- Consumes: Task 2's README quick start (installation mirrors it), Task 3's EN tagline.
- Produces: page slugs Task 5 links to: `/hortix/getting-started/introduction/`, `/hortix/guide/manual-restore/`, `/hortix/guide/security/`, etc.

- [ ] **Step 1:** Read noix-docs `CLAUDE.md` ("Every page", "New product") and `src/content/docs/ddev-sync/` as the tone and shape model.
- [ ] **Step 2: Read before writing** the Hortix sources each page describes, at `main`: `internal/labels`, `internal/config` (incl. `deploy/compose/hortix.example.yml`), `internal/catalog`, `internal/restore*`, `internal/notify`, `internal/metrics`, `internal/auth`, and the audit commits `git log --oneline deddb2f..3466778` (per-target agent logins, credentials only for listed jobs, safety archive below the job, enrollment token revoked with the agent, archive file key). Write the pages; release-candidate note on the introduction; the encryption-key story on installation and security; the two open behaviours (standalone agent id vs enrolled id; revoked agents) described as current behaviour "may change in a later release".
- [ ] **Step 3: Prove the manual restore page:** run a demo hub (reuse `/private/tmp/claude-501/s/529062470958/scratchpad/demo` if it still exists, else all-in-one compose + MinIO + a small PostgreSQL or MariaDB and a volume), make a backup, then follow `manual-restore.md`'s commands verbatim on the downloaded archive with the key until the dump and the volume files are back. Fix the page until it works; transcript (redacted) in the report.
- [ ] **Step 4: Screenshots** in the same demo (dark appearance): overview, job page, restore wizard; referenced where they help; alt text.
- [ ] **Step 5: Verify:** `npm ci && npm run check && npm test && npm run build` green (links validated); stack-name grep over `src/content/docs/hortix` → none.
- [ ] **Step 6:** Commit in the worktree `docs(hortix): getting started and guide`.

### Task 5: Docs: reference and known limitations (noix-docs)

**Files (same worktree and branch as Task 4):**
- Create: `src/content/docs/hortix/reference/{labels,configuration,command-line,archive-format,known-limitations,troubleshooting,changelog}.md`

**Interfaces:**
- Consumes: Task 4's guide slugs.

- [ ] **Step 1: Write the reference pages** from the sources: every `hortix.*` label (`internal/labels`), every config key and env override incl. `*_file` and `${VAR}` (`internal/config`), every subcommand and flag (`internal/cli`), the archive layout as far as manual restore needs (`internal/archive`); changelog page points to GitHub releases.
- [ ] **Step 2: Diff against the code:** list the labels the parser accepts and the config keys the loader reads (grep the sources), and compare with the pages both ways; a missing or invented entry is a defect. Show both lists in the report.
- [ ] **Step 3: Known limitations:** from `docs/plans/2026-12-08-hortix-plan-1-followups.md` and `docs/plans/2026-12-08-hortix-plan-2-followups.md`, every item a user can run into (data not backed up, restore surprises, operational gaps), in plain words with a workaround where one exists; leave internal hardening out; list which follow-ups you included and excluded in the report. Link it from the introduction.
- [ ] **Step 4: Verify** as Task 4 step 5.
- [ ] **Step 5:** Commit `docs(hortix): reference and known limitations`.

### Task 6: Cross-check and handover

**Files:** fixes only, in whichever repo a check fails; Hortix `docs/releasing.md` (final paths of the two branches/worktrees).

- [ ] **Step 1:** Hortix: `make lint test web-lint web-test web-build build` green on `chore/release-candidate`.
- [ ] **Step 2:** noix-docs and noix.dev builds green again after any fix.
- [ ] **Step 3: Consistency:** noix.dev EN `tagline` == `products.ts` tagline; website FAQ/comparison claims each backed by a docs page or the README (list claim → source in the report); README, docs installation and compose agree on the image line and steps; known limitations are not contradicted by the website.
- [ ] **Step 4:** `docs/releasing.md` names the noix-docs and noix.dev branches and worktree paths; commit any fixes per repo (`docs: …`/`fix: …`).
