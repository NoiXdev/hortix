# Development

How to build, run and test Hortix from a checkout. The repository's
conventions (code structure, commits, TDD) are in [CLAUDE.md](../CLAUDE.md).

## Prerequisites

- Go (the version in `go.mod`), with `CGO_ENABLED=0` builds.
- Node 24 or later with npm, for the web UI in `web/` (CI and the image use
  Node 26).
- Docker, for `make test-integration`, `make test-e2e` and `make image`.
- golangci-lint v2, for `make lint`.
- Chromium for Playwright, once: `cd web && npx playwright install chromium`.

`go build ./...` and `go test ./...` work without Node:
`internal/web/dist/index.html` is a committed placeholder that `go:embed`
takes when the real web UI is not built.

## Make targets

| Target | What it does |
|---|---|
| `make build` | Builds the web UI, then `bin/hortix` with it embedded (`scripts/build-with-web.sh` swaps the build in for the placeholder and always puts the placeholder back). |
| `make test` | Go unit tests (`go test -race -cover ./...`). |
| `make test-integration` | Go tests tagged `integration`; needs Docker. |
| `make test-e2e` | The Go end-to-end tests in `e2e/` (hub, agents, MinIO in containers); needs Docker. |
| `make lint` | golangci-lint. |
| `make image` | `docker build -t hortix:dev .` |
| `make web-deps` | `npm ci` in `web/` when `node_modules` is missing. Run `cd web && npm ci` yourself after a change to `package-lock.json`. |
| `make web-build` | Builds the web UI into `web/dist`. |
| `make web-test` | The web UI's unit tests (Vitest). |
| `make web-lint` | ESLint over `web/`. |
| `make web-e2e` | The browser flows (Playwright) against the real binary; see below. |
| `make api-gen` | Regenerates `web/src/api/schema.d.ts` from the hub's OpenAPI document. |
| `make proto-lint`, `make proto-gen` | Lints and regenerates the agent-hub protocol code from `proto/` with pinned tools in `.bin/`. |

## Web UI

The UI is a React app in `web/`, built by Vite and embedded into the binary.
The hub serves it from every path outside `/api`.

To work on it with hot reload, run a hub on port 8080 and the Vite dev server
next to it:

```sh
make build
HORTIX_DATA_DIR=$(mktemp -d) HORTIX_SECRET_KEY=$(openssl rand -hex 32) \
  HORTIX_HUB_LISTEN=127.0.0.1:8080 bin/hortix hub
# in a second shell:
cd web && npm run dev
```

Open the address Vite prints; it forwards `/api` to the hub. On a fresh data
directory the hub logs a setup token (`setup_token=...`) for the setup screen.

Strings live in `web/src/i18n/en` and `web/src/i18n/de`; a unit test fails
when the German catalogue lacks a key.

### API types

The SPA's API types are generated from the hub's own OpenAPI document. After
changing an API shape, run `make api-gen` and commit
`web/src/api/schema.d.ts`; CI fails when it is stale.

## Browser end-to-end tests

`make web-e2e` (or `cd web && npm run e2e`) runs the Playwright specs in
`web/e2e/`:

- `setup-login`: first-run setup with the logged token, logout, login.
- `manage`: targets, policies, the default policy, an in-use delete and the
  one-time enrollment token.
- `totp`: enabling TOTP and signing in with a code.
- `viewer`: what the viewer role does not see.

The suite runs `make build` once. Every test then starts its own
`bin/hortix hub` on free loopback ports with an empty data directory and a
random secret key, reads the setup token from the hub's log, and stops the
hub afterwards. No Docker is needed. On a failure, the report has a trace, a
screenshot and the hub's log with the setup token removed; the artifacts go
to `web/.tmp/test-results`, and in CI the HTML report to
`web/.tmp/playwright-report`. When the CI job fails, both are uploaded as
the `web-e2e-report` artifact (kept for 7 days); the job times out after 20
minutes.

Run one spec with `npx playwright test e2e/totp.spec.ts`, or watch it with
`--headed` or `--ui`.
