# Releasing Hortix

Releases are cut by the `release` workflow (`.github/workflows/release.yml`),
which calls the organization's shared workflow
`NoiXdev/github-workflows/.github/workflows/create_docker_changelog_version_release.yaml`.
It computes the next version, writes it into `version.json`, builds the
multi-architecture image (`linux/amd64`, `linux/arm64`) with the version as the
`VERSION` build argument, pushes it to Docker Hub, commits `version.json` and
`CHANGELOG.md` to `main`, tags, creates the GitHub release and announces it.

A `guard` job runs first: the workflow only runs from `main`, and only for a
commit whose `ci` push run is green. That exact commit is what gets released.

## Inputs

- `bump`: `patch`, `minor` or `major` (default `major`).
- `prerelease_id`: `none`, `rc`, `beta` or `alpha` (default `rc`).
- `dry_run`: build everything, push nothing (default `true`).

A pre-release publishes only its version tag; `latest` and the short semver
tags move only for a final release.

## Versions

`version.json` holds `0.0.0` until the first release (the shared
`compute-version` action cannot read a `-dev` suffix). With `bump: major` and
`prerelease_id: rc` the first release is `1.0.0-rc.1`, tag `v1.0.0-rc.1`.

Later candidates:

- While the id stays `rc`, `bump` is ignored and the number counts up:
  `1.0.0-rc.2`, `1.0.0-rc.3`.
- A different id keeps the base version: `beta` after `rc` gives `1.0.0-beta.1`.
- Promotion to the final release: `prerelease_id: none` gives `1.0.0`
  (`bump` is ignored) and also moves `latest`.

The released image reports its version as the tag, with a leading `v`
(`hortix version` prints `hortix v1.0.0-rc.1`), because the shared workflow passes the
tag as the `VERSION` build argument.

The compose files (`deploy/compose/*.yml`, as
`${HORTIX_IMAGE:-noixdev/hortix:<version>}`), the README and the docs pin the
image by version. The shared workflow does not touch these files: before
releasing a new candidate, bump the pin in `deploy/compose/*.yml`, the README
and the docs.

## Go-live checklist (first release candidate, v1.0.0-rc.1)

Do these in order, in one sitting. GitHub environments are not available for
private repositories on the organization's Free plan, and the release job
needs the `release` environment for its Docker Hub secrets. So the repository
goes public first, and the release runs on a public repository.

The cost: from step 2 until the docs deploy in step 6, the public README pins the tag
`1.0.0-rc.1`, which does not exist on Docker Hub yet, and links to docs at
`https://docs.noix.dev/hortix/` that are not deployed yet. Keep that window
short. Alternatives the owner may choose instead: the GitHub Team plan
(environments for private repositories), or repository-level secrets without an
environment, which is a change to `release.yml`.

1. **Push `main`.** Local `main` is ahead of `origin/main` with the dependency
   merges and a hub fix: push it. Then merge `chore/release-candidate` into
   `main`, push, and wait until the `ci` run on `main` is green (the release
   guard requires it).
2. **Make the repository public.**
3. **Prepare the release environment and Docker Hub.**
   - Create the environment `release` on `NoiXdev/hortix` with the deployment
     rule "selected branches: `main`".
   - The registry credentials come from the organization, as for Pulsix: the
     organization secrets `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN` and the
     organization variable `DOCKERHUB_NAMESPACE=noixdev` are visible to this
     repository. Add only the repository variable `DOCKERHUB_IMAGE=hortix`.
   - The organization secret `DISCORD_WEBHOOK_RELEASE_NOTIFICATION` is visible
     too, so a real run posts its notes to Discord. For rc.1 the notes are the
     raw history (see step 5). To skip the post, set an environment secret of
     the same name on `release` to a placeholder; it overrides the
     organization secret, and the announcement step never fails the release.
   - Make sure the repository `noixdev/hortix` on Docker Hub is public once
     the first real run has pushed it.
4. **Release.**
   - Run the `release` workflow as a dry run: `bump: major`,
     `prerelease_id: rc`, `dry_run: true`. It must report `1.0.0-rc.1`.
   - Run it for real: same inputs, `dry_run: false`.
   - Pull the tag and check it: `docker pull noixdev/hortix:1.0.0-rc.1`, then
     `docker run --rm noixdev/hortix:1.0.0-rc.1 version`. Walk the quick start
     with it.
5. **Replace the GitHub pre-release body.** The first release's notes are
   generated from the whole history (about 175 commits) and include
   implementation details. Replace the body with a short user-facing summary:
   the README's "What it does" list plus links to
   <https://docs.noix.dev/hortix/> and the website. The committed
   `CHANGELOG.md` keeps the raw list.
6. **Merge and deploy** the noix-docs branch `docs/hortix` (its own worktree;
   do not use the main checkout).
7. **noix.dev:** on the branch `feat/hortix`, set the Logbuch post date and
   `updated:` to the day of the release and set
   `docs: https://docs.noix.dev/hortix/` in both project pages
   (`src/content/projects/{de,en}/hortix.md`), then merge and deploy
   `feat/hortix`.

The release commits `version.json` and `CHANGELOG.md` straight to `main`. The
repository has no branch protection; if some is added later, the release must
be allowed to push.
