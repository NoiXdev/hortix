# Contributing to Hortix

Thanks for your interest in contributing.

## Before you start

Hortix is developed in the open but led by NoiXdev. For anything larger than a small
fix, please open an issue first so we can agree on the approach. The project's
conventions (code structure, tests, the web UI on Brix) are in [CLAUDE.md](CLAUDE.md)
and [docs/development.md](docs/development.md); designs live in [docs/specs](docs/specs)
and implementation plans in [docs/plans](docs/plans).

## Building and testing

```bash
make test              # unit tests (race detector on)
make test-integration  # tests against real containers (needs Docker)
make lint              # the Go linters
make build             # bin/hortix with the web UI built and embedded (needs Node)

make web-lint          # the web UI's linter
make web-test          # the web UI's unit tests
make web-e2e           # end-to-end tests against a real hub
```

Every change comes with tests; we work test first. CI must pass.

## Branching

- `main` holds release-ready code.
- Feature branches are created off `main`, named `feat/<topic>`, `fix/<topic>` or
  `docs/<topic>`. History stays linear: rebase onto `main` instead of merging it in.

## Commit messages

We use [Conventional Commits](https://www.conventionalcommits.org/); CI checks them:

- `feat(restore): map a job onto another host`
- `fix(agent): keep the cached policy after a hub restart`
- `docs: describe the SFTP target`

## Pull requests

1. Create a branch off `main`.
2. Make your change, including tests.
3. Run `make lint test` (and `make web-lint web-test` for changes under `web/`).
4. Database migrations are additive only. A changed API shape needs `make api-gen`
   and the regenerated `web/src/api/schema.d.ts` in the same pull request.
5. A change users can see needs an update of the user documentation; mention it in
   the pull request.
6. Open the pull request against `main`. A maintainer will review.

## Reporting security issues

See [SECURITY.md](SECURITY.md). Do **not** file public issues for vulnerabilities.
