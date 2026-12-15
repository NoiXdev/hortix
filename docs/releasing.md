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

Do these in order, in one sitting. The release runs while the repository is
still private (the image on Docker Hub is public either way), so the pinned tag
exists before anyone can read the README. The repository goes public right
before the docs deploy, so a dead docs link from the README, or a dead
repository link from the docs, lasts minutes.

1. **Prepare the repository settings and Docker Hub.**
   - Create the environment `release` on `NoiXdev/hortix` with the deployment
     rule "selected branches: `main`".
   - Add the environment secrets `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN`
     (a token with push access to `noixdev/hortix`).
   - Add the environment variables `DOCKERHUB_NAMESPACE=noixdev` and
     `DOCKERHUB_IMAGE=hortix`.
   - Optional: the secret `DISCORD_WEBHOOK_RELEASE_NOTIFICATION` for the
     release announcement.
   - Make sure the repository `noixdev/hortix` exists on Docker Hub and is
     public.
   - Put secrets on the environment, not on the repository or organization, so
     only the release job receives them.
2. **Merge the Hortix branch** `chore/release-candidate` into `main` and wait
   for the `ci` run on `main` to turn green.
   - Run the `release` workflow as a dry run: `bump: major`,
     `prerelease_id: rc`, `dry_run: true`. It must report `1.0.0-rc.1`.
   - Run it for real: same inputs, `dry_run: false`.
   - Pull the tag once and walk the quick start with it:
     `docker pull noixdev/hortix:1.0.0-rc.1`.
3. **Make the repository public.**
4. **Merge and deploy** the noix-docs branch `docs/hortix`. It lives in the
   worktree `/Users/noidee/_dev/noix-docs-hortix`; do not use the main
   checkout `/Users/noidee/_dev/noix-docs`.
5. **noix.dev:** in the worktree `/Users/noidee/_dev/noix.dev-hortix` (branch
   `feat/hortix`), set the Logbuch post date and `updated:` to the day of the
   release and set `docs: https://docs.noix.dev/hortix/` in both project pages
   (`src/content/projects/{de,en}/hortix.md`), then merge and deploy
   `feat/hortix`.

The release commits `version.json` and `CHANGELOG.md` straight to `main`. The
repository has no branch protection; if some is added later, the release must
be allowed to push.
