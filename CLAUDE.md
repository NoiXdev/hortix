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

## Workflow

- TDD: failing test first, watch it fail for the right reason, then implement.
- Conventional Commits (`feat`/`fix`/`docs`/`refactor`/`perf`/`test`/`build`/`ci`/`chore`);
  CI enforces them via `scripts/check-conventional-commits.sh`.

## Commands

- `make test` - unit tests (`go test -race -cover ./...`)
- `make test-integration` - tests tagged `integration` (needs Docker)
- `make test-e2e` - tests tagged `e2e`
- `make lint` - golangci-lint (gofmt -s, govet, errcheck, staticcheck, revive, gosec)
- `make build` - static binary at `bin/hortix`
- `make image` - `docker build -t hortix:dev .`

## Docs

- Specs: `docs/specs/`
- Plans: `docs/plans/`
