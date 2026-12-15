# Hortix

Label-driven Docker backup tool. One Go binary `hortix` with subcommands;
later packages live under `internal/` and register commands via
`cli.Register(name, cli.Command{...})`.

## Language

Everything in the repo is English (code, comments, commits, specs, plans).

## Code structure

- Domain packages depend on small interfaces; constructor injection.
- No package-level mutable state and no `init()` side effects (the CLI command
  table `cli.defaultRegistry` is the one documented exception: the built-in
  commands are registered by `newRegistryWith(Deps)`, and further commands are
  added via `cli.Register` at startup, before `cli.Run` is called, never from
  `init()`). Commands get their collaborators through `cli.Deps`.
- Time and randomness are injected (clock interface) wherever behaviour depends on them.
- Wrap errors with context: `fmt.Errorf("verb thing: %w", err)`.
- Unexported by default; one responsibility per file (~400 lines is a split signal).
- Table-driven tests.

## Package map

Process modes (`internal/cli`): `hub`, `agent` (with a hub or standalone),
`all-in-one` (hub plus embedded agent), plus the Plan 1 commands.

- `agent` - agent runtime: enrollment, identity, scheduler, executor, outbox, policy cache, hub session
- `agentpb` - generated protobuf/gRPC code of the agent-hub protocol (`proto/`)
- `api` - hub REST API under `/api/v1` (huma), session auth, problem JSON
- `archive` - the archive format (tar + zstd + age, manifest)
- `auth` - hub users, argon2id, sessions, first-run setup, config users, audit log
- `backup` - one job into one encrypted archive (hooks, dumps, volumes, paths, stop)
- `buildinfo` - version stamped at build time
- `ca` - hub's internal CA: agent client certs, gRPC server cert
- `catalog` - targets, policies, notification channels, credentials, assignments, config reconcile, effective policy
- `cli` - subcommand dispatch and the hub/agent/all-in-one wiring of the agent side
- `config` - YAML config: load, `${VAR}`/`*_file` secrets, env overrides, validation
- `dbcreds` - database credentials of a labeled container
- `delivery` - sentinel errors of a hub-to-agent push
- `discovery` - labeled containers grouped into jobs
- `dockerx` (+`dockerxfake`) - narrow Docker engine adapter
- `dump` - database dumps/restores via docker exec
- `enroll` - enrollment tokens, agents and their certificates
- `exclude` - `hortix.exclude` glob matching
- `extract` - safe tar extraction
- `hub` - hub domain services: inventory, policy pusher, stream sink
- `hubkey` - the hub's own age key
- `hubrpc` - hub gRPC surface: enroll, renew, agent stream, registry
- `hubserver` - hub process wiring: startup, listeners, reload, shutdown
- `jobrun` - backup, upload to every target, retention
- `labels` - `hortix.*` label parsing
- `metrics` - Prometheus `/metrics` and JSON `/health` (bearer token `hub.metrics_token`)
- `monitor` - hub loop: missed scheduled runs and offline agents
- `notify` - notifications: event routing, outbox, en/de rendering, e-mail and webhook senders, retrying dispatcher, failure and recovery alerts per job
- `policyrev` - revision hash of an effective policy
- `restore` - restore planning and execution
- `restores` - hub restore records, archive listing from the targets, orchestration
- `retention` - GFS keep selection
- `runs` - run ingestion, listing and run-now
- `secretbox` - AES-256-GCM sealing under `HORTIX_SECRET_KEY`
- `store` - hub SQLite store and migrations
- `target` (+`targetfake`) - remote archive storage (S3)
- `web` - serves the embedded SPA (`dist/` holds a committed placeholder)

Web UI: `web/` is the React SPA (Vite, TypeScript, Tailwind), built into
`web/dist` and embedded by `make build`; its API types in
`web/src/api/schema.d.ts` are generated from `hortix openapi`. The SPA builds
on Brix (`@noix-dev/brix-react`, pinned exactly) with the Hortix theme from
`brand/brix-theme.css`; pages import Brix components directly (no wrapper
layer). `web/src/ui/` holds only Hortix's own pieces, guarded by
`web/src/ui/noWrappers.test.ts`. Theme, appearance keys and the one-CSS-file
rule: `docs/development.md` ("Brix and the Hortix theme").

## Workflow

- TDD: failing test first, watch it fail for the right reason, then implement.
- Conventional Commits (`feat`/`fix`/`docs`/`refactor`/`perf`/`test`/`build`/`ci`/`chore`);
  CI enforces them via `scripts/check-conventional-commits.sh`.

## Commands

- `make test` - unit tests (`go test -race -cover ./...`)
- `make test-integration` - tests tagged `integration` (needs Docker)
- `make test-e2e` - tests tagged `e2e`
- `make lint` - golangci-lint (gofmt -s, govet, errcheck, staticcheck, revive, gosec)
- `make build` - static binary at `bin/hortix`, with the web UI built and embedded (needs Node)
- `make web-build` / `make web-test` / `make web-lint` - build, unit-test and lint the SPA in `web/`
- `make api-gen` - regenerate `web/src/api/schema.d.ts` after changing an API shape (commit it)
- `make image` - `docker build -t hortix:dev .`
- Releases: see `docs/releasing.md` (release workflow and go-live checklist)

## Docs

- Specs: `docs/specs/`
- Plans: `docs/plans/`
