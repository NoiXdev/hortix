# Hortix Plan 1 — Brand, Skeleton, Agent Core (CLI) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship the Hortix brand assets, the repository skeleton, and a CLI that discovers label-configured containers, writes one encrypted archive per job, uploads it to S3, applies retention, and restores it — without a hub.

**Architecture:** One Go binary (`cmd/hortix`) with subcommands. Domain packages under `internal/` talk to Docker only through the `dockerx.Engine` interface (real impl on the moby client, fake for unit tests). A backup is `discovery → backup.Runner (hooks, dumps, copies) → archive.Writer (tar → zstd → age) → jobrun (upload, retention)`. Restore is `archive.Reader → restore.BuildPlan → restore.Restorer.Execute`, using a helper container (the Hortix image itself) to write into volumes.

**Tech Stack:** Go 1.27, `github.com/moby/moby/client`, `github.com/minio/minio-go/v7`, `filippo.io/age`, `github.com/klauspost/compress/zstd`, `github.com/bmatcuk/doublestar/v4`, `github.com/google/uuid`, `github.com/testcontainers/testcontainers-go`, golangci-lint; brand tooling Node + `opentype.js`, `rsvg-convert`.

**Spec:** `docs/specs/2026-12-08-hortix-design.md` (sections 1–7, 10–12 for this plan).

**Plan series:** Plan 1 (this) = milestones 1–2. Plan 2 = hub (auth, store, enrollment, stream, UI, agent mode, all-in-one). Plan 3 = rsync, notifications, missed runs, metrics. Plan 4 = restore UI. Plan 5 = docs, website, v1.0.

## Global Constraints

- Module path `github.com/noixdev/hortix`; Go `1.27`; licence MIT ("Copyright (c) 2026 NoiX").
- Everything in the repo is English. Commits: Conventional Commits, footer `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- Public texts (README, image description) contain no implementation stack names (no Go, gRPC, React, SQLite …). Docker, S3, rsync, MySQL, PostgreSQL are product features and may be named.
- Label names exactly: `hortix.job`, `hortix.db`, `hortix.db.databases`, `hortix.db.user`, `hortix.db.user-env`, `hortix.db.password-env`, `hortix.db.credential`, `hortix.volumes`, `hortix.paths`, `hortix.stop`, `hortix.pre`, `hortix.post`, `hortix.exclude`.
- Job name must match `^[a-z0-9][a-z0-9_-]{0,62}$`.
- Plain-text passwords in labels are not supported; DB passwords never appear in exec argv or logs (pass via `MYSQL_PWD` / `PGPASSWORD` env of the exec).
- Archives are always age-encrypted (no unencrypted mode in v1). Name: `<job>-<UTC 20060102T150405Z>.tar.zst.age`. Storage key: `<prefix>/<agent-id>/<job>/<name>`; pre-restore archives under `<prefix>/<agent-id>/<job>/pre-restore/<name>`.
- Manifest `format` = `1`; the format only changes additively.
- Docker Swarm: detect and refuse with `ErrSwarmUnsupported` ("Docker Swarm is not supported in this version").
- Brand: ink `#0E1117`, surface `#161B26`, border `#1E2336`, text `#F2F4F8`, muted `#6B7280`, paper `#F6F4EF`, accent gold `#FFB020`, accent-dim `#C98400`; status ok `#34D399`, warn `#FB923C`, fail `#F87171`, unknown `#6B7280`. Gold is never a status colour.
- Image: `noixdev/hortix`, multi-arch `linux/amd64,linux/arm64`.
- The owner renames the repo directory to `hortix` outside this plan; nothing in the code depends on the directory name.

## Review Focus

1. **A container stopped for a consistent copy must be started again** even when the copy, a later member, or the archive write fails (and even on context cancel) — test in Task 9.
2. **Credentials must not leak**: a password with spaces/quotes/`$` works, never shows up in argv, error messages or logs — tests in Tasks 5 and 7.
3. **Scratch volume full**: an `ENOSPC` during archive write fails the run with "scratch volume full", removes the partial file, and still restarts containers — test in Task 9.
4. **A labeled DB container that is not running**: the run fails that entry with a clear message instead of hanging; volume/path copy from stopped containers still works — tests in Tasks 4 and 9.
5. **Restore with an entry that has no matching container on the target** is listed in `Plan.Unmapped` and never silently skipped; the CLI refuses without `--skip-unmapped` — tests in Tasks 12 and 13.

---

### Task 1: Brand assets

**Files:**
- Create: `brand/tools/generate-logos.mjs`, `brand/tools/package.json`, `brand/tokens.css`, `brand/tokens.json`, `brand/README.md`
- Generated (committed): `brand/logo/hortix-mark.svg`, `-mark-light.svg`, `-mark-mono.svg`, `-wordmark.svg`, `-wordmark-light.svg`, `-lockup.svg`, `-lockup-light.svg`, `-banner.svg` (1000×320), `-app-icon.svg` (1024, ink box on gold tile), `-avatar.svg` (1024), `brand/favicon/favicon.svg`, `favicon-16.png`, `favicon-32.png`, `apple-touch-icon.png` (180), `icon-192.png`, `icon-512.png`, `brand/logo/png/*.png` (1200 wide)

**Interfaces:**
- Produces: `brand/logo/hortix-lockup.svg`, `brand/favicon/favicon.svg`, `brand/tokens.css` (custom properties `--hx-*`) — used by Plan 2's SPA and by README.

- [ ] **Step 0: `git init -b main`** and add `.gitignore` (`/bin/`, `/dist/`, `.superpowers/`, `brand/tools/node_modules/`, `*.age`, `/scratch/`).
- [ ] **Step 1: Write `generate-logos.mjs`** by adapting `~/_dev/pulsix/brand/tools/generate-logos.mjs` (same structure: tokens, `mark(fg, ac, {x,y,s})`, outlined wordmark via opentype.js, writers per file). Mark geometry on the 64 grid, stroke width 5, round caps/joins, `fill="none"`:
  - body `M14 28 V49 Q14 55 20 55 H44 Q50 55 50 49 V28` (fg)
  - handle `M26 38 H38` (fg)
  - lid `<rect x="9" y="12" width="46" height="10" rx="3"/>` in `<g transform="rotate(-9 12 20)">` (accent)
  - dark: fg `#F2F4F8`, accent `#FFB020`; light: fg `#0E1117`, accent `#C98400`; mono: both `currentColor`.
  - Wordmark text `hortix`, JetBrains Mono ExtraBold, size 100, tracking `-0.045em`, final `x` in accent, outlined to paths.
- [ ] **Step 2: Write tokens and README** — `tokens.css`/`tokens.json` with the Global Constraints colours (`--hx-ink`, `--hx-surface`, `--hx-border`, `--hx-text`, `--hx-muted`, `--hx-paper`, `--hx-accent`, `--hx-accent-dim`, `--hx-ok`, `--hx-warn`, `--hx-fail`, `--hx-unknown`); `README.md` mirrors `pulsix/brand/README.md` (mark description "archive box, lid lifted", file table, token table, "gold is brand only, never status", regenerate commands).
- [ ] **Step 3: Generate and export**

Run:
```bash
curl -L -o "$SCRATCH/jbm.zip" https://github.com/JetBrains/JetBrainsMono/releases/download/v2.304/JetBrainsMono-2.304.zip && unzip -o "$SCRATCH/jbm.zip" -d "$SCRATCH/jbm"
cd brand/tools && npm install && node generate-logos.mjs .. "$SCRATCH/jbm"
for f in ../logo/*.svg; do rsvg-convert -w 1200 "$f" -o "../logo/png/$(basename "${f%.svg}").png"; done
```
Expected: all files listed above exist; `grep -c "<text" ../logo/*.svg` prints `0` for every file (wordmark outlined).
- [ ] **Step 4: Visual check** — open `brand/logo/png/hortix-lockup.png`, `hortix-lockup-light.png` and `brand/favicon/favicon-16.png`; the lid is gold and tilted, the box readable at 16 px. Compare against the decided concept C1 in `.superpowers/brainstorm/*/content/logo-c-variants.html`.
- [ ] **Step 5: Commit** — `feat(brand): add Hortix logo, favicon set and tokens`.

### Task 2: Repository skeleton, CLI entry, CI, image

**Files:**
- Create: `go.mod`, `cmd/hortix/main.go`, `internal/cli/cli.go`, `internal/cli/version.go`, `internal/cli/cli_test.go`, `internal/buildinfo/buildinfo.go`, `version.json` (`{"version": "0.1.0-dev"}`), `Makefile`, `.golangci.yml`, `.gitignore`, `LICENSE`, `README.md`, `CLAUDE.md`, `CHANGELOG.md`, `Dockerfile`, `.github/workflows/ci.yml`, `scripts/check-conventional-commits.sh` (copy from Pulsix)

**Interfaces:**
- Produces: `cli.Run(ctx context.Context, args []string, stdout, stderr io.Writer) int` — dispatches subcommands by `args[0]`; later tasks register commands via `cli.Register(name string, cmd Command)` with `type Command struct { Summary string; Hidden bool; Run func(ctx context.Context, args []string, out, errOut io.Writer) error }`. Unknown command → usage on stderr, exit 2; command error → message on stderr, exit 1.
- Produces: `buildinfo.Version string` (set via `-ldflags "-X github.com/noixdev/hortix/internal/buildinfo.Version=..."`, default `"dev"`).

- [ ] **Step 2: Write the failing test** `internal/cli/cli_test.go`:
  - `TestRunVersion`: `Run(ctx, []string{"version"}, &out, &errOut)` returns `0`, `out` == `"hortix dev\n"`.
  - `TestRunUnknown`: `Run(ctx, []string{"nope"}, …)` returns `2`, `errOut` contains `unknown command "nope"` and `Usage: hortix <command>`.
  - `TestRunHiddenNotInUsage`: a registered `Hidden` command is runnable but absent from usage.
- [ ] **Step 3: Run** `go test ./internal/cli/` → FAIL (package missing).
- [ ] **Step 4: Implement** `cli.Run`, `cli.Register`, `version` command, `cmd/hortix/main.go` (`os.Exit(cli.Run(signal.NotifyContext(...), os.Args[1:], os.Stdout, os.Stderr))`). Stdlib `flag` per subcommand; no CLI framework.
- [ ] **Step 5: Run** `go test ./internal/cli/` → PASS.
- [ ] **Step 6: Tooling** — `Makefile` targets `test` (`go test -race -cover ./...` excluding build tags), `test-integration` (`go test -race -tags integration -timeout 900s ./...`), `test-e2e` (`go test -tags e2e -timeout 1200s ./e2e/...`), `lint` (`golangci-lint run ./...`), `build` (`CGO_ENABLED=0 go build -ldflags ... -o bin/hortix ./cmd/hortix`), `image` (`docker build -t hortix:dev .`). `.golangci.yml`: enable gofmt (simplify), govet, errcheck, staticcheck, revive, gosec.
- [ ] **Step 7: Dockerfile** — stage 1 `golang:1.27-alpine` builds static binary with version ldflag from build-arg `VERSION`; stage 2 `alpine:3.22` + `ca-certificates`, `ENTRYPOINT ["/usr/local/bin/hortix"]`, `VOLUME /var/lib/hortix`. Run `make image && docker run --rm hortix:dev version` → `hortix dev` (or the build-arg value).
- [ ] **Step 8: CI** `.github/workflows/ci.yml`: jobs `commits` (conventional commits script on PR range), `lint`, `test`, `integration` (ubuntu runner has Docker), `image` (buildx, both platforms, no push).
- [ ] **Step 9: Docs** — `README.md` (public: what Hortix does, quick start placeholder pointing to docs, logo `brand/logo/hortix-lockup.svg`, no stack names); `CLAUDE.md` (internal: layering rules from Pulsix — domain packages depend on interfaces, no package-level state, injected clock; TDD; English; test commands; spec/plan locations `docs/specs`, `docs/plans`); `LICENSE` MIT.
- [ ] **Step 10: Verify** `make lint test build` → all pass.
- [ ] **Step 11: Commit** — `build: scaffold hortix repository, CLI entry and CI`.

### Task 3: Label parsing

**Files:**
- Create: `internal/labels/labels.go`, `internal/labels/labels_test.go`

**Interfaces:**
- Produces:
```go
type DBKind string
const (DBMySQL DBKind = "mysql"; DBPostgres DBKind = "postgres")
type DBSpec struct { Kind DBKind; Databases []string; User, UserEnv, PasswordEnv, Credential string }
type Spec struct { Job string; DB *DBSpec; Volumes, Paths, Exclude []string; Stop bool; Pre, Post string }
type Problem struct { Label, Message string }
func Parse(l map[string]string) (*Spec, []Problem) // (nil, nil) when hortix.job is absent
```

- [ ] **Step 1: Write table test `TestParse`** with cases:
  - no `hortix.job` → `nil, nil`
  - `hortix.job=shop`, `hortix.volumes="uploads, config"` → `Volumes == []string{"uploads","config"}` (trimmed, empty items dropped)
  - `hortix.job=Shop!` → spec `nil`, problem on `hortix.job` "invalid job name"
  - `hortix.db=mariadb` → `Kind == DBMySQL` (alias); `hortix.db=mongo` → problem "unsupported database type \"mongo\"", `DB == nil`
  - `hortix.db.databases=a,b` without `hortix.db` → problem "hortix.db.databases requires hortix.db"
  - `hortix.stop=yes` → problem "must be true or false"; `"TRUE"` → `Stop == true`
  - `hortix.paths=relative/dir` → problem "path must be absolute", path dropped
  - `hortix.db.password=secret` → problem "plain-text passwords are not supported; use hortix.db.password-env or hortix.db.credential"
  - unknown `hortix.foo` → problem "unknown label"
- [ ] **Step 2: Run** `go test ./internal/labels/` → FAIL.
- [ ] **Step 3: Implement `Parse`.** Problems never abort the whole spec except an invalid/missing job name.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(labels): parse hortix container labels`.

### Task 4: Docker engine adapter

**Files:**
- Create: `internal/dockerx/engine.go` (types + interface), `internal/dockerx/moby.go` (real impl), `internal/dockerx/moby_integration_test.go` (`//go:build integration`), `internal/dockerx/dockerxfake/fake.go`

**Interfaces:**
- Produces:
```go
type Mount struct { Type string /* "volume" | "bind" */; Name, Source, Destination string }
type Container struct {
    ID, Name, Image string; Labels map[string]string; Env []string; Running bool; Mounts []Mount
    ComposeProject, ComposeService string; ComposeNumber int
}
type EngineInfo struct { SwarmActive bool }
type ExecResult struct { ExitCode int; Stderr string }
type HelperSpec struct { Image, VolumesFrom string; Cmd []string; Stdin io.Reader }
type Engine interface {
    Info(ctx context.Context) (EngineInfo, error)
    ListContainers(ctx context.Context) ([]Container, error) // all states, fully inspected
    Exec(ctx context.Context, id string, cmd, env []string, stdin io.Reader, stdout io.Writer) (ExecResult, error)
    CopyFrom(ctx context.Context, id, path string) (io.ReadCloser, error) // tar stream, works on stopped containers
    Stop(ctx context.Context, id string, timeout time.Duration) error
    Start(ctx context.Context, id string) error
    RunHelper(ctx context.Context, h HelperSpec) (ExecResult, error) // --rm, network none, waits, returns exit code + stderr tail
}
var ErrNotRunning = errors.New("container is not running")
func NewMoby(host string) (Engine, error) // host "" = DOCKER_HOST / default socket
```
- Produces: `dockerxfake.Engine` — in-memory containers, records calls (`Calls []string` like `"stop shop-app"`), scriptable `ExecFunc`, `CopyFromFunc`, `RunHelperFunc`, and error injection per method.

- [ ] **Step 1: Write integration test** `TestMobyRoundTrip` (real daemon): start `alpine:3.22` with a named volume at `/data` and label `hortix.job=t`; assert `ListContainers` finds it with `Mounts[0].Type=="volume"`, `Destination=="/data"`, compose fields empty; `Exec` of `sh -c 'echo hi > /data/a && echo -n err >&2; exit 3'` returns `ExitCode 3`, `Stderr "err"`; `Stop`; `CopyFrom(id, "/data")` on the stopped container yields a tar containing `data/a`; `Exec` on stopped container returns `ErrNotRunning`; `RunHelper` with `VolumesFrom` + `Cmd ["cat","/data/a"]` returns exit 0.
- [ ] **Step 2: Run** `go test -tags integration ./internal/dockerx/` → FAIL.
- [ ] **Step 3: Implement `NewMoby`** with `github.com/moby/moby/client` (API version negotiation). Exec: demultiplex stdout/stderr (stdcopy), stderr kept as last 4 KiB. Compose fields from labels `com.docker.compose.project`, `com.docker.compose.service`, `com.docker.compose.container-number`.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Write the fake** (used from Task 5 on); a tiny `TestFakeRecordsCalls` covers it.
- [ ] **Step 6: Commit** — `feat(dockerx): add docker engine adapter and fake`.

### Task 5: Discovery and credential resolution

**Files:**
- Create: `internal/discovery/discovery.go`, `internal/discovery/discovery_test.go`, `internal/dbcreds/dbcreds.go`, `internal/dbcreds/dbcreds_test.go`

**Interfaces:**
- Consumes: `labels.Parse`, `dockerx.Engine`, `dockerx.Container`.
- Produces:
```go
// discovery
type ResolvedVolume struct { Label string; Mount dockerx.Mount }
type Member struct { Container dockerx.Container; ServiceKey string; Spec labels.Spec; Volumes []ResolvedVolume; Paths []string }
type Problem struct { Container, Label, Message string }
type Job struct { Name string; Members []Member; Problems []Problem } // Members sorted by ServiceKey
var ErrSwarmUnsupported = errors.New("Docker Swarm is not supported in this version")
func Discover(ctx context.Context, eng dockerx.Engine) ([]Job, error) // jobs sorted by Name
// dbcreds
type Credentials struct { User, Password string }
type Lookup func(ctx context.Context, name string) (Credentials, error) // nil in CLI mode
func Resolve(ctx context.Context, eng dockerx.Engine, c dockerx.Container, db labels.DBSpec, lookup Lookup) (Credentials, error)
```

- [ ] **Step 1: Write `TestDiscover`** (fake engine), cases:
  - two containers with `hortix.job=shop` and one with `hortix.job=blog` → 2 jobs, `shop` has 2 members.
  - ServiceKey = compose service (`db`); without compose = container name; two members in one job with the same service from different projects → both keys become `<project>.<service>` and a problem "duplicate service name in job; using project-qualified names".
  - compose replicas 1 and 2 of the same service → only number 1 kept, problem "service has 2 replicas; only replica 1 is backed up".
  - `hortix.volumes=uploads` matches mount whose `Name` is `shop_uploads` (compose project prefix `shop_`) and also a mount whose `Name` is exactly `uploads`; no match → problem "volume \"uploads\" is not mounted in this container".
  - `hortix.paths=/var/www/storage` where only `/var/www` is a bind mount → kept; `/etc/app` not under any mount → problem "path is not on a volume or bind mount" and dropped.
  - label problems from `labels.Parse` are carried into `Job.Problems` with the container name.
  - `Info` returns `SwarmActive` → `ErrSwarmUnsupported`.
- [ ] **Step 2: Write `TestResolve`** cases (fake `Exec` serving `cat` for `*_FILE`):
  - mysql, env `MARIADB_ROOT_PASSWORD=p w$"x` → `{root, p w$"x}`.
  - mysql, only `MYSQL_USER=app`, `MYSQL_PASSWORD=s` → `{app, s}`.
  - mysql, `MYSQL_ROOT_PASSWORD_FILE=/run/secrets/db` → password read via exec `cat /run/secrets/db`, trailing newline trimmed.
  - postgres, `POSTGRES_PASSWORD=s` (no user) → `{postgres, s}`.
  - `PasswordEnv: "DB_PASS"` overrides conventions; `UserEnv` likewise; `User` literal wins over env.
  - `Credential: "shop-db"` with `lookup == nil` → error "credential \"shop-db\" needs a hub".
  - nothing found → error `no database credentials found (checked: MYSQL_ROOT_PASSWORD, MARIADB_ROOT_PASSWORD, MYSQL_USER/MYSQL_PASSWORD, MARIADB_USER/MARIADB_PASSWORD)`; the error text of every case never contains the password value.
- [ ] **Step 3: Run** `go test ./internal/discovery/ ./internal/dbcreds/` → FAIL.
- [ ] **Step 4: Implement** both. Resolution order: `Credential` → explicit `User`/`UserEnv`/`PasswordEnv` → image conventions (mysql: `MYSQL_ROOT_PASSWORD`, `MARIADB_ROOT_PASSWORD` with user root, then `MYSQL_USER`/`MYSQL_PASSWORD`, `MARIADB_USER`/`MARIADB_PASSWORD`; postgres: `POSTGRES_USER` default `postgres`, `POSTGRES_PASSWORD`), each with `_FILE` variant.
- [ ] **Step 5: Run** → PASS.
- [ ] **Step 6: Commit** — `feat(discovery): group labeled containers into jobs and resolve db credentials`.

### Task 6: Archive format

**Files:**
- Create: `internal/archive/manifest.go`, `internal/archive/writer.go`, `internal/archive/reader.go`, `internal/archive/name.go`, `internal/archive/archive_test.go`

**Interfaces:**
- Produces:
```go
const FormatVersion = 1
type EntryKind string // "db", "db-globals", "volume", "path"
type Entry struct {
    Kind EntryKind; Service, Name, Path string // Path = location in tar: file for db, dir prefix for volume/path
    Image, DBKind, VolumeName, MountDestination string; SHA256 string; Size int64
}
type Manifest struct {
    Format int; HortixVersion, AgentID, AgentName, Job string; CreatedAt time.Time; Entries []Entry
}
func NewWriter(w io.Writer, recipients []age.Recipient) (*Writer, error)
func (w *Writer) AddFile(e Entry, r io.Reader) (Entry, error)            // fills SHA256/Size
func (w *Writer) AddTree(e Entry, tarStream io.Reader, exclude []string) (Entry, error) // re-roots docker tar under e.Path, drops doublestar matches relative to the copied root; SHA256 over the re-written member bytes in order
func (w *Writer) Close(m Manifest) error // writes manifest.json as the LAST tar member, then closes tar, zstd, age
func ReadManifest(r io.Reader, ids []age.Identity) (Manifest, error)
func Extract(r io.Reader, ids []age.Identity, want func(Entry) bool, m Manifest, fn func(e Entry, content io.Reader) error) error
// fn gets a single file stream for db entries and a tar stream (paths relative to the entry root) for volume/path entries
func Name(job string, t time.Time) string                 // "<job>-20261208T020000Z.tar.zst.age" (UTC)
func ParseName(name string) (job string, t time.Time, ok bool)
func DBPath(service, db, ext string) string               // "db/<service>/<db><ext>"
func GlobalsPath(service string) string                   // "db/<service>/_globals.sql"
func VolumePath(service, volumeLabel string) string       // "volumes/<service>/<label>"
func PathPath(service, p string) string                   // "paths/<service>/<p with leading / removed and / replaced by __>"
```

- [ ] **Step 1: Write tests:**
  - `TestRoundTrip`: write one db file, one volume tree (built in-test as docker-style tar with root dir `data/`), close with a manifest; `ReadManifest` returns `Format 1`, entries with non-empty `SHA256`; `Extract` yields identical bytes and file names relative to the entry root.
  - `TestExclude`: tree with `cache/x`, `keep/y`, exclude `["cache/**"]` → only `keep/y` in archive.
  - `TestWrongKey`: reading with another identity → error containing "no identity matched".
  - `TestChecksumMismatch`: corrupt a member's content after manifest creation (write a tampered archive by hand) → `Extract` returns error "checksum mismatch for <path>".
  - `TestName`: `Name("shop", 2026-12-08 03:00:00 +01:00)` == `"shop-20261208T020000Z.tar.zst.age"`; `ParseName` round-trips; `ParseName("shop-garbage")` → ok false.
  - `TestPathPath`: `PathPath("app","/var/www/storage")` == `"paths/app/var__www__storage"`.
- [ ] **Step 2: Run** `go test ./internal/archive/` → FAIL.
- [ ] **Step 3: Implement.** Pipeline `tar → zstd (level default) → age.Encrypt`. Readers stream; `ReadManifest` scans to the last member.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(archive): add encrypted tar.zst archive format with manifest`.

### Task 7: Database dumpers

**Files:**
- Create: `internal/dump/dump.go`, `internal/dump/mysql.go`, `internal/dump/postgres.go`, `internal/dump/dump_test.go`, `internal/dump/dump_integration_test.go` (`//go:build integration`)

**Interfaces:**
- Consumes: `dockerx.Engine`, `dbcreds.Credentials`, `labels.DBKind`.
- Produces:
```go
type Dumper interface {
    ListDatabases(ctx context.Context) ([]string, error)
    Dump(ctx context.Context, db string, w io.Writer) error
    Globals(ctx context.Context, w io.Writer) (bool, error) // false (no-op) for MySQL
    Restore(ctx context.Context, db string, r io.Reader) error // drops and recreates db, then imports
    RestoreGlobals(ctx context.Context, r io.Reader) error
    Ext() string // ".sql" (MySQL) or ".dump" (Postgres)
}
func New(kind labels.DBKind, eng dockerx.Engine, containerID string, cred dbcreds.Credentials) (Dumper, error)
```

- [ ] **Step 1: Write unit test `TestNoPasswordInArgv`** (fake engine records exec cmd + env): for both kinds, every recorded `cmd` slice contains no element equal to or containing the password; env contains `MYSQL_PWD=<pw>` / `PGPASSWORD=<pw>`. `TestExecFailureMessage`: exec exit 2 with stderr `Access denied` → error `mysql dump of "shop" failed (exit 2): Access denied`, error text without password.
- [ ] **Step 2: Write integration tests** (testcontainers `mariadb:11`, `mysql:8.4`, `postgres:17`): create DBs `shop` and `blog` with one table + row each; `ListDatabases` == `[blog shop]` (MySQL excludes `information_schema`, `performance_schema`, `mysql`, `sys`; Postgres excludes `template0`, `template1`, `postgres`); `Dump("shop")` then insert another row, `Restore("shop", dump)` → row count back to 1; Postgres `Globals` output contains `CREATE ROLE`.
- [ ] **Step 3: Run** both → FAIL.
- [ ] **Step 4: Implement.** MySQL: probe `command -v mariadb-dump` and fall back to `mysqldump` (same for `mariadb`/`mysql` client); dump flags `--single-transaction --routines --events --triggers <db>` (without `--databases`, so the dump has no `CREATE DATABASE`/`USE` and imports into the recreated database); restore `DROP DATABASE IF EXISTS`/`CREATE DATABASE` then pipe into client with `-D <db>`. Postgres: `pg_dump -Fc -U <user> <db>`; `pg_dumpall --globals-only`; restore `pg_restore --clean --create --if-exists -U <user> -d template1`; globals via `psql -d postgres`. Database names are passed as separate argv elements and validated against `^[A-Za-z0-9_$-]{1,64}$` before use in SQL.
- [ ] **Step 5: Run** unit + integration → PASS.
- [ ] **Step 6: Commit** — `feat(dump): dump and restore mysql/mariadb and postgres via docker exec`.

### Task 8: S3 target and retention

**Files:**
- Create: `internal/target/target.go`, `internal/target/s3.go`, `internal/target/s3_integration_test.go` (`//go:build integration`), `internal/target/targetfake/fake.go`, `internal/retention/retention.go`, `internal/retention/retention_test.go`

**Interfaces:**
- Produces:
```go
// target
type ObjectInfo struct { Key string; Size int64; ModTime time.Time }
type Target interface {
    Name() string
    Put(ctx context.Context, key string, r io.Reader, size int64) error
    List(ctx context.Context, prefix string) ([]ObjectInfo, error) // keys relative to the target prefix
    Get(ctx context.Context, key string) (io.ReadCloser, error)
    Delete(ctx context.Context, key string) error
}
type S3Config struct { Name, Endpoint, Region, Bucket, Prefix, AccessKey, SecretKey string; PathStyle, Insecure bool }
func NewS3(cfg S3Config) (Target, error)
func ArchiveKey(agentID, job, name string) string     // "<agent-id>/<job>/<name>"
func PreRestoreKey(agentID, job, name string) string  // "<agent-id>/<job>/pre-restore/<name>"
// retention
type Policy struct { KeepLast, KeepDaily, KeepWeekly, KeepMonthly int }
type Item struct { Key string; Time time.Time }
func Select(items []Item, p Policy) (keep, drop []Item)
const PreRestoreTTL = 7 * 24 * time.Hour
```

- [ ] **Step 1: Write `TestSelect`** (table): zero policy → keep all; never drops the newest item; `KeepLast 2` of 5 → keeps 2 newest; `KeepDaily 3` with 2 archives per day over 5 days → keeps newest of each of the 3 newest days; `KeepWeekly 2` uses ISO weeks (2026-12-27 and 2026-12-28 are different ISO weeks); rules combine as union (restic semantics); input order irrelevant.
- [ ] **Step 2: Write `TestS3` integration** (testcontainers MinIO): `Put`/`List`/`Get`/`Delete` with `Prefix "backups"` and `PathStyle true`; `List("a1/shop/")` returns keys without the `backups/` prefix; `Put` of a 20 MiB stream with `size -1` works (multipart).
- [ ] **Step 3: Run** → FAIL.
- [ ] **Step 4: Implement** with `minio-go/v7`; retention per restic's algorithm (daily = `YYYY-MM-DD`, weekly = ISO `YYYY-Www`, monthly = `YYYY-MM`, all in UTC).
- [ ] **Step 5: Run** → PASS.
- [ ] **Step 6: Commit** — `feat(target): add s3 target and gfs retention`.

### Task 9: Backup runner

**Files:**
- Create: `internal/backup/runner.go`, `internal/backup/lock.go`, `internal/backup/runner_test.go`

**Interfaces:**
- Consumes: `discovery.Job`, `dockerx.Engine`, `dbcreds.Resolve`, `dump.New`, `archive.NewWriter`, `archive.Name`, entry path helpers.
- Produces:
```go
type Options struct {
    AgentID, AgentName, HortixVersion, ScratchDir string
    Recipients []age.Recipient
    Lookup dbcreds.Lookup          // may be nil
    MinFreeBytes uint64            // default 1 GiB
    StopTimeout time.Duration      // default 30s
    Now func() time.Time
}
type StepResult struct { Name string; OK bool; Message string; Duration time.Duration }
type Result struct { Job, ArchiveName, ArchivePath string; Size int64; Manifest archive.Manifest; Steps []StepResult }
type Runner struct { /* eng, opts */ }
func NewRunner(eng dockerx.Engine, opts Options) *Runner
func (r *Runner) Run(ctx context.Context, job discovery.Job) (Result, error)
var ErrJobBusy = errors.New("job is already running")
var ErrScratchFull = errors.New("scratch volume full")
```

- [ ] **Step 1: Write `runner_test.go`** with the fake engine and a generated age identity:
  - `TestRunHappyPath`: job with db member (mysql) + app member (volume `uploads`, path `/var/www/storage`, `stop=true`, `pre`, `post`) → call order in fake: `exec pre`, db dumps, `stop app`, `copy uploads`, `copy /var/www/storage`, `start app`, `exec post` with env `HORTIX_STATUS=success`; archive exists in `ScratchDir` named `archive.Name(job, now)`; manifest has `db`, `volume`, `path` entries.
  - `TestRestartsAfterCopyFailure`: `CopyFrom` fails → `Run` returns error, fake shows `start app` after `stop app`, `post` ran with `HORTIX_STATUS=failure`, no archive file left in `ScratchDir`.
  - `TestRestartsOnCancel`: context cancelled during copy → container started again (start uses a fresh background context with 30 s timeout).
  - `TestScratchFull`: writer target returns `syscall.ENOSPC` → `errors.Is(err, ErrScratchFull)`, partial file removed, container restarted.
  - `TestFreeSpaceCheck`: scratch dir free < `MinFreeBytes` (inject `freeBytes func(dir string) (uint64, error)`) → fails before any `stop`/`exec` with "not enough free space in scratch (need 1.0 GiB, have …)".
  - `TestDBContainerNotRunning`: db member not running → step "dump db" fails with "database container shop-db is not running"; run returns error; other members were still not stopped (fail fast before stops).
  - `TestBusy`: two concurrent `Run` for the same job → second returns `ErrJobBusy` (lock file `<ScratchDir>/<job>.lock`, flock).
  - `TestPasswordNotInSteps`: no `StepResult.Message` contains the db password.
- [ ] **Step 2: Run** `go test ./internal/backup/` → FAIL.
- [ ] **Step 3: Implement.** Order: lock → free-space check → resolve credentials and check DB containers running (fail fast) → `pre` hooks → dumps (per db, plus Postgres globals) → per member: stop if `Stop`, copy volumes then paths, start (deferred, fresh context) → archive `Close` → `post` hooks (always; env `HORTIX_STATUS`, `HORTIX_JOB`). Writes to `<name>.partial`, renamed on success.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(backup): run a job into one encrypted archive`.

### Task 10: Job run (upload + retention)

**Files:**
- Create: `internal/jobrun/jobrun.go`, `internal/jobrun/jobrun_test.go`

**Interfaces:**
- Consumes: `backup.Runner`, `target.Target`, `retention.Select`, `archive.ParseName`.
- Produces:
```go
type TargetResult struct { Target string; Uploaded bool; Deleted []string; Err error }
type Outcome struct { Backup backup.Result; Targets []TargetResult }
type ExecOptions struct { AgentID string; KeepLocal, PreRestore bool; Now func() time.Time }
// PreRestore: upload under target.PreRestoreKey and skip GFS retention
func Execute(ctx context.Context, r *backup.Runner, job discovery.Job, targets []target.Target, p retention.Policy, o ExecOptions) (Outcome, error)
func ApplyRetention(ctx context.Context, t target.Target, agentID, job string, p retention.Policy, now time.Time) ([]string, error)
```

- [ ] **Step 1: Write tests** (target fake): upload to two targets, one `Put` fails → `Outcome.Targets` shows one ok, one with error, returned error non-nil ("1 of 2 targets failed"); retention runs only on targets whose upload succeeded; `ApplyRetention` ignores keys that don't parse with `archive.ParseName` and ignores `pre-restore/` for GFS but deletes pre-restore objects older than `PreRestoreTTL`; local archive deleted after all uploads succeeded unless `keepLocal`.
- [ ] **Step 2: Run** → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(jobrun): upload archives to targets and apply retention`.

### Task 11: Helper extract command

**Files:**
- Create: `internal/extract/extract.go`, `internal/extract/extract_test.go`, `internal/cli/helper.go`

**Interfaces:**
- Produces: `extract.Into(dest string, tarStream io.Reader, clean bool) error` — with `clean`, removes everything *inside* `dest` (not `dest` itself), then extracts; rejects entries with `..` or absolute names ("unsafe path in archive"), preserves mode, uid/gid and mtime, recreates symlinks without following them.
- Produces: hidden CLI command `hortix helper extract --dest <dir> [--clean]` reading the tar from stdin.

- [ ] **Step 1: Write tests:** clean+extract replaces old contents; `../evil` entry rejected and nothing written; symlink entry pointing outside dest is created as a link but no write goes through it (a later file entry under the link path → "unsafe path in archive").
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(extract): add safe tar extraction for restore helper`.

### Task 12: Restore engine

**Files:**
- Create: `internal/restore/plan.go`, `internal/restore/restorer.go`, `internal/restore/plan_test.go`, `internal/restore/restorer_test.go`

**Interfaces:**
- Consumes: `archive.Manifest`/`Entry`/`Extract`, `discovery.Job`, `dump.New`, `dbcreds.Resolve`, `dockerx.Engine.RunHelper`.
- Produces:
```go
type Selection struct { All bool; Paths []string /* archive Entry.Path values */; IncludeGlobals bool }
type Step struct { Entry archive.Entry; Member discovery.Member }
type Plan struct { Steps []Step; Unmapped []archive.Entry; Stop []string /* container names */ }
func BuildPlan(m archive.Manifest, job discovery.Job, sel Selection) (Plan, error)
type SafetyBackup func(ctx context.Context, job discovery.Job) error
type Restorer struct { /* eng, helperImage, lookup, safety */ }
func NewRestorer(eng dockerx.Engine, helperImage string, lookup dbcreds.Lookup, safety SafetyBackup) *Restorer
func (r *Restorer) Execute(ctx context.Context, p Plan, job discovery.Job, archivePath string, ids []age.Identity, m archive.Manifest) error
func Describe(p Plan) []string // human lines for the confirmation prompt
```

- [ ] **Step 1: Write `plan_test.go`:** db entry maps to member with same ServiceKey and a DB spec; volume entry maps by `MountDestination`; path entry maps by path under a mount; entry with no member → `Unmapped`; `db-globals` only included with `IncludeGlobals`; `Selection.Paths` filters; `Stop` lists all non-DB members of the job (DB containers keep running); unknown selection path → error "archive has no entry \"…\"". `Describe` lines include "will DROP and recreate database shop in shop-db" and "will replace contents of /data in shop-app".
- [ ] **Step 2: Write `restorer_test.go`** (fake engine): call order `safety` → `stop app` → `helper extract --dest /data --clean` (volumes-from app, stdin = entry tar) → db restore exec → `start app`; safety failure aborts before any stop ("safety backup failed; nothing was changed"); a failure *before the first write* (e.g. extracting the first entry's stream fails before the helper starts) → stopped containers are started again; a failure *after the first write* (helper or DB import fails) → stopped containers are **left stopped** (a half-restored app must not run), and the error lists restored entries, the failed entry, the containers left stopped, and the hint "restore the pre-restore archive or fix and start them manually".
- [ ] **Step 3: Run** → FAIL. **Step 4: Implement.** Archive read twice (manifest already passed in; `Extract` with `want` from plan). **Step 5: Run** → PASS.
- [ ] **Step 6: Commit** — `feat(restore): plan and execute restores with safety backup`.

### Task 13: CLI commands and end-to-end test

**Files:**
- Create: `internal/cli/keygen.go`, `internal/cli/discover.go`, `internal/cli/backup.go`, `internal/cli/archive.go`, `internal/cli/restore.go`, `internal/cli/config.go` (env/flag → targets, identity, agent ID), `internal/cli/commands_test.go`, `e2e/backup_restore_test.go` (`//go:build e2e`), `deploy/compose/example.yml`

**Interfaces:**
- Consumes: everything above.
- Produces CLI (all flags also readable from env `HORTIX_<FLAG_UPPER_SNAKE>`):
  - `hortix keygen --out <file>` → writes age identity (0600), prints recipient.
  - `hortix discover` → table `JOB  SERVICE  CONTAINER  WHAT` + problems; exit 0 even with problems.
  - `hortix backup --job <name>|--all --recipient <age1…> (repeatable) | --recipient-file <f> [--keep-last N --keep-daily N --keep-weekly N --keep-monthly N] [--keep-local]` with S3 from `HORTIX_S3_ENDPOINT`, `_REGION`, `_BUCKET`, `_PREFIX`, `_ACCESS_KEY`, `_SECRET_KEY`, `_PATH_STYLE`, `_INSECURE`; no target configured → archive stays in scratch, path printed.
  - `hortix archive list --job <name>`; `hortix archive inspect <key|file> --identity <f>` → manifest as table (`--json` for JSON).
  - `hortix restore --job <name> --archive <key|file> --identity <f> [--only <entry-path> …] [--include-globals] [--skip-unmapped] [--no-safety-backup] [--yes]` → prints `Describe` lines, asks `Type the job name to confirm:` unless `--yes`; refuses with exit 1 when `Unmapped` non-empty and no `--skip-unmapped`.
  - The restore safety backup is `jobrun.Execute(..., ExecOptions{PreRestore: true})` to the configured targets; with no target, the safety archive stays in scratch and its path is printed.
  - Agent identity: `HORTIX_AGENT_ID` or UUID persisted in `<HORTIX_DATA_DIR>/agent-id` (default `/var/lib/hortix`); name `HORTIX_AGENT_NAME` or hostname. Scratch `<HORTIX_DATA_DIR>/scratch`. Helper image `HORTIX_HELPER_IMAGE` default `noixdev/hortix:<buildinfo.Version>`.

- [ ] **Step 1: Write `commands_test.go`** (fakes injected through a `cli.Deps` struct with `Engine`, `Targets`, `Stdin`, `Now`): restore without `--yes` and wrong confirmation → exit 1, nothing executed; restore with unmapped entries → exit 1, message lists them; `backup` with no recipient → exit 2 "at least one --recipient or --recipient-file is required"; `discover` prints problems.
- [ ] **Step 2: Write e2e test** `TestBackupRestoreRoundTrip` (needs `make image`, real Docker, MinIO + MariaDB + Postgres via testcontainers): labeled MariaDB (`hortix.job=e2e`, `hortix.db=mysql`), labeled Postgres in the same job, alpine app with volume `uploads` (`hortix.volumes=uploads`, `hortix.stop=true`); write rows and a file; `hortix backup --job e2e` against MinIO; mutate rows and file; `hortix restore --archive <listed key> --yes`; assert rows and file back to original; a `pre-restore/` object exists in MinIO; run `hortix backup` 4 times with `--keep-last 2` → 2 regular archives remain.
- [ ] **Step 3: Run** unit → FAIL; implement commands; unit → PASS.
- [ ] **Step 4: Run** `make image && make test-e2e` → PASS.
- [ ] **Step 5: Example compose** `deploy/compose/example.yml` showing the CLI-mode container with socket, data volume, env for S3 and a cron-style `command` (`backup --all`) — documented as interim until Plan 2's agent scheduler.
- [ ] **Step 6: Verify** `make lint test test-integration` → all pass.
- [ ] **Step 7: Commit** — `feat(cli): add keygen, discover, backup, archive and restore commands`.
