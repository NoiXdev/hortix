# Hortix release candidate: release, docs, website

Status: draft, 2026-12-15. Milestone 6 ("Release") of
[the Hortix design](2026-12-08-hortix-design.md) §12/§13, cut down to a first
public release candidate.

## Intent

Hortix goes public as a NoiXdev product the way Pulsix did: a first release
candidate that people can install and try, honestly labelled as not finished,
with user documentation on docs.noix.dev and a project page on noix.dev. Real
users then show which of the open follow-ups matter.

## Goals

1. **A release candidate `v1.0.0-rc.1`** built and published by the shared
   NoiXdev release workflow: a multi-arch image (`linux/amd64`, `linux/arm64`)
   `noixdev/hortix:1.0.0-rc.1` on Docker Hub, a git tag, a GitHub pre-release
   and a generated changelog.
2. **User docs** in `noix-docs` under `src/content/docs/hortix/`, so someone
   who has never seen Hortix can install it, back up a first container,
   restore it, and restore an archive by hand without Hortix.
3. **A project page** on noix.dev (DE + EN) with short link and a Logbuch
   launch post, consistent with the docs.
4. **The repo ready to be public:** README with a quick start and links to the
   docs, compose files that work with the candidate, a list of known
   limitations users can read.

## Non-goals

- A stable 1.0. Promotion to `v1.0.0` is a later decision.
- Fixing the open follow-ups (`docs/plans/2026-12-08-hortix-plan-1-followups.md`,
  `docs/plans/2026-12-08-hortix-plan-2-followups.md`). Ones users can run into
  are documented as known limitations instead. The two open owner questions
  there (standalone agent id vs enrolled UUID; revoked-agent behaviour) stay
  open; the docs describe current behaviour.
- Automated doc screenshots (approach B below). Screenshots are taken once.
- New product features, UI changes, a docs site in German.
- Renaming the local checkout directory (`docker-backup-manager`); the GitHub
  repo is already `NoiXdev/hortix`.

## Anti-goals (a failure even if everything technically works)

- **Overpromising.** Any page that suggests Hortix is production-ready, or a
  claim the code does not back. Facts come from the code, the README and the
  docs; claims about other products must be checkable on their own websites.
- **A quick start that does not work.** Commands or compose files that pull a
  tag that does not exist (a pre-release does not move `latest`), or that
  skip a required step (setup token, secret key, encryption key backup).
- **Implementation stack in public copy** (README, docs, website, release
  notes summary): no language or framework names. Naming what the user
  touches is fine (Docker, Docker Compose, S3, SFTP, MySQL/MariaDB,
  PostgreSQL, webhooks, Prometheus).
- **A link to a page that is not live:** noix.dev links to docs only once they
  are deployed; docs and website link to the GitHub repo only once it is
  public.
- **Losing the encryption key story.** A user who follows the docs must learn
  that without the hub's key (or their own age identity) archives cannot be
  restored, and how to keep a copy.
- **Anything going live without the owner.** No merge to `main` of noix-docs
  or noix.dev, no repo visibility change, no release run, no secrets set by
  the builder.

## Constraints

- Release through `NoiXdev/github-workflows/.github/workflows/create_docker_changelog_version_release.yaml@main`,
  as Pulsix's `release.yml` does: dispatch-driven, `environment: release`
  holding the registry credentials as environment secrets (the owner creates
  them), `version_file: version.json`, `version_build_arg: VERSION`,
  root `Dockerfile`. A pre-release publishes exactly one image tag.
- The workflow generates `CHANGELOG.md` from Conventional Commits.
- noix-docs rules: its `CLAUDE.md` ("New product", "Every page"): title +
  one-sentence description per page, `sidebar.order`, links validated at
  build, a topic in `astro.config.mjs`, an entry in `src/data/products.ts`
  with the tagline copied from the EN project page. Docs are in English.
- noix.dev rules: its `CLAUDE.md` and `docs/specs/2026-11-12-website-redesign.md`:
  every schema field, both languages (EN a natural rewrite, "du" in DE),
  short sentences, no superlatives, `updated:` set, short link in
  `astro.config.mjs` and `nginx/default.conf`, a `launch` Logbuch post (DE +
  EN) dated to the first public release.
- Each repo's own CI must pass on the branch.

## Approaches

- **A. One plan across the three repos, owner flips the switches (chosen).**
  Work on a branch per repo; a go-live checklist for the owner at the end.
  Keeps the ordering (docs live before the website links them) in one place.
- **B. As A, plus a script that regenerates doc screenshots from the demo.**
  Keeps images current with one command, but adds a script to maintain; worth
  it only while the UI still changes often. Not now.
- **Three separate plans, one per repo.** Rejected: the parts depend on each
  other's order and content (tagline, links, limitations), which separate
  plans would have to re-coordinate.

The owner chose a release candidate like Pulsix over a stable v1.0, and
approach A.

## Design

### Hortix repo (branch `chore/release-candidate`)

- `.github/workflows/release.yml`: `workflow_dispatch` with `bump`,
  `prerelease_id` (default `rc`) and `dry_run` inputs, calling the shared
  workflow with `product_name: Hortix`, `platforms: linux/amd64,linux/arm64`,
  `version_file: version.json`, `version_build_arg: VERSION`,
  `dockerfile: Dockerfile`, `environment: release`, `secrets: inherit`.
  A `guard` job as in Pulsix's `release.yml`: only from `main`, only for a
  commit whose `ci` push run is green, and that commit passed to the shared
  workflow as `ref` (my call: copy Pulsix's guard whole, integration job
  included). Version: the shared `compute-version` action cannot read
  `0.1.0-dev`, so `version.json` becomes `0.0.0`; `bump: major` with
  `prerelease_id: rc` then yields `1.0.0-rc.1` / tag `v1.0.0-rc.1` (checked
  against the action's logic; the dry run confirms it). The release commits
  `version.json` and `CHANGELOG.md` straight to `main`, as for Pulsix; the
  repo has no branch protection (private, free plan), and if the owner adds
  some later the release needs to be allowed to push.
- `CHANGELOG.md` becomes generated: the hand-written "Unreleased" list is
  removed so the first generated entry is not followed by a stale section.
  The feature summary lives in the README and the docs instead.
- Compose files in `deploy/compose/` and every docs snippet pin the image by
  version (`noixdev/hortix:1.0.0-rc.1`) instead of `latest`. The release
  bumps that pin, or the files reference a variable with that default; the
  builder picks the mechanism that keeps one place to change (my call:
  `image: ${HORTIX_IMAGE:-noixdev/hortix:1.0.0-rc.1}`, so the quick start is
  verified before the release with a locally built image via
  `HORTIX_IMAGE=hortix:dev`; the owner pulls the published tag once after
  the release).
- README (public copy): what Hortix is, a "release candidate" note, a quick
  start (all-in-one with Docker Compose, the setup token, first label), links
  to docs.noix.dev/hortix and noix.dev, image, contributing, licence.
- `docs/known-limitations.md` is not created; known limitations live in the
  user docs (below) so there is one list.

### User docs (noix-docs, branch `docs/hortix`)

Structure `getting-started/`, `guide/`, `reference/`. Required content (the
spec's six topics, made concrete):

- **Getting started:** introduction (what Hortix does, hub and agents,
  release-candidate status), install (all-in-one with Docker Compose; hub with
  separate agents; first-run setup with the setup token; the secret key),
  first backup (label a container, run it now, see the archive).
- **Guide:** labels in practice (databases, volumes, paths, excludes, hooks,
  stop), storage targets (S3-compatible, SFTP with pinned host key),
  policies, schedules and retention, hosts and agents (enrolment, offline
  detection), restore from the web interface (wizard, partial restore, other
  host, safety backup), manual restore without Hortix (decrypt with age,
  unpack, load dumps), config as code (targets/policies/channels/users in the
  config file, read-only in the UI, reload), notifications, users and roles,
  monitoring (`/metrics`, `/health`), security notes (encryption, keys and
  their backup, what the hub stores, agent certificates, network exposure).
- **Reference:** label reference, configuration file and environment
  variables, command line, archive format (as far as needed for manual
  restore), known limitations, troubleshooting, changelog (pointer to GitHub
  releases).

Every statement is checked against the code and config in the Hortix repo.
Screenshots (taken once from a demo hub, dark appearance, no secrets or real
host names) go where they help: overview, job page, restore wizard.

My calls for verification: the builder runs a demo hub (all-in-one with
Docker Compose, MinIO as the S3 target, a small database and a volume to back
up, as in the existing local demo setup), walks the quick start, a backup and
a restore by hand, and takes the screenshots there. The SFTP walkthrough is
checked against the code and the integration tests' SFTP container, not a
real service. The two open owner questions (standalone agent id, revoked
agents) are documented as current behaviour with a note that it may change in
a later release. Known limitations are the follow-ups a user can run into
(data not backed up, restore surprises, operational gaps), in plain words;
internal hardening items are left out.

`astro.config.mjs` topic "Hortix" with groups "Getting started", "Guide",
"Reference"; `src/data/products.ts` entry: tagline from the EN project page,
category self-hosted, `runsOn` along the lines of "Your own server with
Docker", links to the three entry pages, repo, site.

### Website (noix.dev, branch `feat/hortix`)

- `src/content/projects/{de,en}/hortix.md` with every schema field:
  `status: wip`, `category: selfhosted`, tagline (≤ 70 chars), summary saying
  it is a release candidate, audience, platforms (e.g. Docker, Docker
  Compose, S3, SFTP), licence MIT, repo, `docs:` (only once docs are
  deployed), `download:` (GitHub releases), a comparison with established
  tools and an "as of" note, alternatives with when-to-use, FAQ (is it ready,
  what it backs up, where backups go, encryption, restore without Hortix,
  cost), keywords including "<alternative> alternative". Comparison
  candidates (verify each on its own site, drop what cannot be verified):
  offen/docker-volume-backup, Backrest (restic), Duplicati, borgmatic.
- Short link `hortix` in `astro.config.mjs` and `nginx/default.conf`.
- Logbuch post kind `launch`, DE + EN, dated to the day the release runs.
  My call: committed on the branch with the planned date; the owner (or the
  builder on the owner's word) sets the real date and the projects' `updated:`
  in go-live step 5.

### Go-live checklist (for the owner, in this order, in one sitting)

My call on the order: the release runs while the repo is still private (the
image on Docker Hub is public either way), so the pinned tag exists before
anyone can read the README; the repo goes public right before the docs
deploy, so the window with a dead docs link from the README or a dead repo
link from the docs is minutes.

1. Create the `release` environment on `NoiXdev/hortix` (deployment rule:
   `main` only) with the Docker Hub secrets and the image variables the
   shared workflow reads; make sure `noixdev/hortix` exists on Docker Hub.
2. Merge the Hortix branch; run the release workflow as a dry run, then for
   real (`bump: major`, `prerelease_id: rc`); pull the tag once.
3. Make the repo public.
4. Merge and deploy the noix-docs branch.
5. Set the Logbuch date, `updated:` and `docs:`, then merge and deploy the
   noix.dev branch.

## Left to the builder

Page titles and order, wording within the rules above, which screenshots,
how the compose image pin is kept in one place, which follow-ups count as
user-visible limitations, the exact comparison rows.
