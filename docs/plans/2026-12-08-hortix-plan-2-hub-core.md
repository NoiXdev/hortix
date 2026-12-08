# Hortix Plan 2 — Hub Core, Agent Mode, Config as Code Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Run Hortix as a hub with enrolled agents — or as standalone agents — configured entirely by a YAML file and env, with scheduled backups, run reporting and a REST API for targets, policies, jobs and agents. The web UI comes in Plan 3.

**Architecture:**
- **Packages.** New packages under `internal/`:
  - `config`: load, validate and env-override the YAML.
  - `secretbox`: secrets at rest.
  - `store`: SQLite with embedded goose migrations.
  - `ca` and `enroll`: internal CA, tokens.
  - `agentpb`: generated gRPC code.
  - `hubrpc`: Enroll, Renew and the AgentStream server.
  - `catalog`: targets, policies, jobs, the effective policy per agent, config reconcile.
  - `runs`: run ingestion.
  - `auth`: users, sessions, setup.
  - `api`: REST API.
  - `agent`: identity, stream client, policy cache, scheduler, outbox.
  - `hub`: process wiring.
- **Connections.** Agents dial the hub outbound over gRPC with mTLS. Agents hold a cached, encrypted copy of their effective policy and schedule jobs themselves with the Plan 1 `backup.Runner` and `jobrun.Execute`. Results are buffered in an on-disk outbox until the hub acknowledges them.
- **No data through the hub.** Backup data never passes through the hub.

**Tech Stack:** Go 1.27.
- **RPC:** `google.golang.org/grpc` v1.85, `google.golang.org/protobuf` v1.36.12, buf v2 with committed generated code.
- **Storage:** `modernc.org/sqlite` (pure Go, so `CGO_ENABLED=0` stays) and `github.com/pressly/goose/v3`.
- **HTTP:** `github.com/go-chi/chi/v5` and `github.com/danielgtaylor/huma/v2`, the same as Pulsix, so Plan 3 can generate SPA types from the OpenAPI document.
- **Other:** `github.com/robfig/cron/v3` (parser only), `gopkg.in/yaml.v3`, `golang.org/x/crypto/argon2`, `github.com/google/uuid`.

**Spec:** `docs/specs/2026-12-08-hortix-design.md`. This plan covers §4, §4.1, §5.2 (except notifications and rsync), §5.3, §5.4, §6 step 1 and step 8, §6.3, the auth part of §8, the API behind the §8 target and policy management, and §10.

**Pattern source:** `~/_dev/pulsix`. Copy and adapt the code; never import it.
- `internal/ca`: P-384, root valid 3650 days, leaf valid 90 days, renew when less than 1/3 of the validity remains.
- `internal/enrolltoken`: token = `prefix.<id>.<secret>.<ca-pin>`, base64url without padding.
- `internal/agents` (token claim), `internal/agentapi` (stream registry, push), `internal/grpcsrv/auth.go` (`VerifyClientCertIfGiven`, then serial lookup).
- `internal/agent/{enroll,identity,dial,loop}.go` (pinned CA, 0600 files, reconnect backoff 1s doubling to 60s with jitter 0.5).
- `internal/crypto/secretbox.go` (AES-256-GCM).
- `internal/auth/password.go` (argon2id t=3, m=64 MiB, p=2).
- `internal/api/cross_origin.go` (`http.NewCrossOriginProtection`).
- Pulsix uses Postgres and sqlc. Hortix uses SQLite with hand-written queries.

**Plan series:**
- Plan 1 (done): agent core CLI.
- **Plan 2 (this): hub core and agent mode, headless.**
- Plan 3: web UI (overview, host and job pages, management pages, setup, TOTP, de/en).
- Plan 4: rsync, notifications, missed runs, `/metrics`.
- Plan 5: restore from the UI over the stream.
- Plan 6: docs, website, v1.0.

## Global Constraints

- **Commits:** module `github.com/noixdev/hortix`, Go `1.27`, everything in English. Conventional Commits with a footer naming the authoring model. Follow CLAUDE.md:
  - no `init()` and no package-level mutable state; the CLI registry is the only exception
  - inject a clock wherever behaviour depends on time
  - wrap errors as `fmt.Errorf("verb thing: %w", err)`
  - tests are table-driven
  - about 400 lines per file is the signal to split
- **Build:** the static binary stays `CGO_ENABLED=0`. No new cgo dependency.
- **Modes:** subcommands `hortix hub`, `hortix agent`, `hortix all-in-one`, `hortix config validate <file>`, `hortix token create`. Plan 1 commands keep working unchanged.
- **Ports:** hub HTTP default `:8080`, gRPC default `:8443`. API prefix `/api/v1`.
- **Env names:**
  - `HORTIX_CONFIG` (default `/etc/hortix/hortix.yml`; a missing file at the default path is not an error, a missing file at an explicitly set path is)
  - `HORTIX_SECRET_KEY` (64 hex characters = 32 bytes, required for the hub)
  - `HORTIX_DATA_DIR` (default `/var/lib/hortix`)
  - `HORTIX_HUB_URL`, `HORTIX_ENROLL_TOKEN`
  - every scalar config key as `HORTIX_<PATH>`, for example `hub.grpc_listen` → `HORTIX_HUB_GRPC_LISTEN`. Env beats the file. Lists cannot be set through env.
- **Secret config fields** (`secret_key`, `access_key`, `password`, `enroll_token`):
  - The value must be `${VAR}` or come from the `<field>_file` variant.
  - A literal value fails validation with `<path>: secrets must come from ${VAR} or <field>_file`.
  - `${VAR}` expansion works in every string value; an unset variable is an error naming it.
- **IDs:** config ids match `^[a-z0-9][a-z0-9_-]{0,62}$`. IDs created through the API are UUIDv4 strings. All references use ids.
- **Managed resources** (target and policy ids that come from the file) are read-only through the API. The API answers `409` with `{"detail":"managed by config file <path>"}`. Duplicating one yields an API-owned copy.
- **Removal on reload:** a managed resource that is no longer in the file is deleted if unreferenced. If it is still referenced it stays, read-only, with `config_removed=true`, and the reload reports a warning.
- **Secrets at rest:** sealed with AES-256-GCM under `HORTIX_SECRET_KEY`. API responses never contain secret values; they return `"<field>_set": true` instead. Logs and errors never contain secrets.
- **Agent policy cache:** encrypted with a key derived via HKDF-SHA256 from the agent's private key DER, with info `"hortix policy cache v1"`.
- **Auth:**
  - argon2id with t=3, m=64 MiB, p=2, 32-byte key, PHC string
  - session cookie `hortix_session`: HttpOnly, SameSite=Lax, Path=/, Secure when `hub.public_url` starts with `https://`, TTL 12h sliding
  - roles `admin` and `viewer`
  - every mutating request goes through `http.NewCrossOriginProtection`
- **Data flow:** data never passes through the hub. The hub stores status, sizes, durations, steps, warnings, problems and the manifest JSON.
- **Not in this plan:** rsync targets fail validation with `type rsync is not supported yet`. Notification keys are unknown keys, and unknown keys fail validation. Cancelling a running run and restore commands over the stream come in Plan 5.

## Review Focus

1. **The hub is unreachable when a schedule fires.** The agent runs the job from its cached policy, buffers the result and delivers it exactly once after reconnecting. The hub stores it idempotently by `run_id`. A job discovered while offline gets the cached default policy. Tested in Tasks 11 and 12.
2. **Config reload.** A target that is removed from the file but still referenced by a policy stays, read-only, with a warning. An unreferenced one is deleted. Renaming in the file keeps the id and every reference. Tested in Task 8.
3. **Token and certificate abuse.** A used, expired or wrong-secret token is rejected. A revoked agent's live stream is cut, and it cannot reconnect or renew. A third concurrent stream from one agent supersedes the oldest. Tested in Tasks 4, 5 and 7.
4. **Secrets never leak.** API responses, logs, errors, the audit log and the on-disk policy cache never contain a target secret, a password or a private key in plain text. Tested in Tasks 2, 10, 14 and 15.
5. **A run-now request for a busy, offline or unknown job** gets a clear answer and never runs a job twice concurrently:
   - busy → the result has status `skipped_busy`
   - offline agent → `409 agent offline`
   - unknown job → `404`

   Tested in Tasks 11, 12 and 14.

---

### Task 1: Plan 1 follow-ups (first items)

**Files:**
- Modify: `internal/discovery/nested.go`, `internal/backup/copy.go`, `internal/extract/file.go`, `internal/restore/preflight.go`, plus their tests.
- Modify: `docs/plans/2026-12-08-hortix-plan-1-followups.md` (remove the three items).

- [ ] **Step 1: Write failing tests:**
  - `TestNestedIgnoresTmpfs`: a member with a `type: tmpfs` mount below a declared volume gets no problem, and `copy.go` adds no exclude for it.
  - `TestIntoFileExcludedEmptyStream`: file mode, empty tar stream, `Base(dest)` matches a `--keep` pattern → nil error, file untouched. An empty stream without a matching keep is still `unsafe path in archive`.
  - `TestPreflightMissingDestination`: a volume or path step whose destination does not exist in the member's `Mounts` (paths: no mount covers it) → preflight error `destination <dir> no longer exists in <name>`, before the safety backup, nothing changed.
- [ ] **Step 2: Run** `go test ./internal/discovery ./internal/backup ./internal/extract ./internal/restore` → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `fix: ignore tmpfs nested mounts, tolerate excluded single files, check restore destinations`.

### Task 2: Secret box and config package

**Files:**
- Create: `internal/secretbox/box.go`, `box_test.go`.
- Create: `internal/config/{config.go,load.go,env.go,validate.go}` and their tests.
- Create: `internal/cli/configcmd.go` and its test.

**Interfaces:**
- Produces: `secretbox.New(key [32]byte) *Box`; `(*Box).Seal(plain, aad []byte) ([]byte, error)`; `(*Box).Open(sealed, aad []byte) ([]byte, error)`; `secretbox.ParseHexKey(s string) ([32]byte, error)` (error text `HORTIX_SECRET_KEY must be 64 hex characters`).
- Produces the schema types, `yaml` tags exactly as shown, `KnownFields(true)`:
```go
type File struct {
    Hub        Hub        `yaml:"hub"`
    Agent      Agent      `yaml:"agent"`
    Targets    []Target   `yaml:"targets"`
    Policies   []Policy   `yaml:"policies"`
    Encryption Encryption `yaml:"encryption"`
    Users      []User     `yaml:"users"`
    Credentials []Credential `yaml:"credentials"`
    Path       string     `yaml:"-"` // file the config came from, "" if none
}
type Hub struct { Listen, GRPCListen, GRPCPublicAddr, PublicURL, DataDir, SecretKey string } // yaml: listen, grpc_listen, grpc_public_addr, public_url, data_dir, secret_key(+_file)
type Agent struct { Name, HubURL, EnrollToken, DataDir, Timezone, HelperImage string; DiscoveryInterval time.Duration } // yaml: name, hub_url, enroll_token(+_file), data_dir, timezone, helper_image, discovery_interval
type Target struct { ID, Name, Type string; S3 *S3 } // yaml: id, name, type, s3
type S3 struct { Endpoint, Region, Bucket, Prefix, AccessKey, SecretKey string; PathStyle, Insecure bool } // access_key(+_file), secret_key(+_file), path_style, insecure
type Policy struct { ID, Name, Schedule string; Default bool; Targets []string; Retention Retention }
type Retention struct { KeepLast, KeepDaily, KeepWeekly, KeepMonthly int } // keep_last …
type Encryption struct { Recipients []string; KeepPrivateKey *bool } // keep_private_key, default true
type User struct { Username, Role, Password string } // password(+_file); role admin|viewer
type Credential struct { ID, User, Password string } // DB login referenced by `hortix.db.credential: <id>`; password(+_file) is a secret field
```
- Produces: `config.Load(path string, explicit bool, getenv func(string) string, readFile func(string) ([]byte, error)) (File, error)`. Order: read the YAML → expand `${VAR}` → resolve `*_file` → apply `HORTIX_<PATH>` env → apply defaults → `Validate`.
  - Defaults: `hub.listen` `:8080`, `hub.grpc_listen` `:8443`, `data_dir` `/var/lib/hortix`, `agent.timezone` `UTC`, `agent.discovery_interval` `60s`.
- Produces: `config.Validate(f File) []error`:
  - ids are unique and well-formed
  - target type is `s3` (rsync → "not supported yet")
  - policy targets exist
  - schedules parse as 5-field cron
  - at most one `default: true`
  - recipients parse with `age.ParseRecipients`
  - roles are valid
  - the secret-field rule from Global Constraints holds
- Produces the CLI command `hortix config validate <file>`: prints `ok` and exits 0, or prints one error per line and exits 1.

- [ ] **Step 1: Write failing tests:**
  - `TestBoxRoundTripAndAAD`: a wrong AAD or a tampered byte fails Open.
  - `TestParseHexKey`, table-driven.
  - `TestLoad`, table-driven:
    - full example file
    - `${VAR}` expanded
    - unset var → error naming it
    - `secret_key_file` read
    - literal secret rejected with the exact text
    - env `HORTIX_HUB_GRPC_LISTEN` beats the file
    - unknown key rejected
    - missing default path → empty File, no error
    - missing explicit path → error
  - `TestValidate`, table-driven, one case per rule.
  - `TestConfigValidateCommand`.
  - `TestLoadErrorsNeverContainSecrets`: a resolved secret value never appears in any error.
- [ ] **Step 2: Run** `go test ./internal/secretbox ./internal/config ./internal/cli` → FAIL. **Step 3: Implement** (secretbox: port Pulsix `internal/crypto/secretbox.go`). **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(config): add YAML config with env overrides, secret files and validation`.

### Task 3: Hub store foundation

**Files:**
- Create: `internal/store/store.go`, `internal/store/migrate.go`, `internal/store/migrations/00001_init.sql`, `internal/store/store_test.go`.

**Interfaces:**
- Produces: `store.Open(ctx, path string) (*Store, error)`.
  - The DSN pragmas are `journal_mode=WAL`, `busy_timeout=5000`, `foreign_keys=on`.
  - It applies the embedded goose migrations with the `sqlite3` dialect, `//go:embed migrations/*.sql`.
- Produces: `(*Store).DB() *sql.DB`; `(*Store).Close() error`; `(*Store).Tx(ctx, fn func(*sql.Tx) error) error`; settings `(*Store).Setting(ctx, key string) ([]byte, bool, error)` and `PutSetting(ctx, key string, v []byte) error`.
- Migration `00001_init.sql` creates `settings(key TEXT PRIMARY KEY, value BLOB NOT NULL)`. Later tasks add their own numbered migrations. Additive only.

- [ ] **Step 1: Write failing tests:**
  - `TestOpenMigratesAndReopens`: open, put a setting, close, reopen, read it back.
  - `TestOpenConcurrentWriters`: two goroutines each perform 100 writes; no `SQLITE_BUSY` error.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(store): add SQLite store with embedded migrations`.

### Task 4: Internal CA and enrollment tokens

**Files:**
- Create: `internal/ca/{ca.go,csr.go}` and tests.
- Create: `internal/enroll/{token.go,service.go}` and tests.
- Create: `internal/store/migrations/00002_agents.sql`.
- Create: `internal/cli/token.go` and its test.

**Interfaces:**
- Produces: `ca.New(st Store, box *secretbox.Box, now func() time.Time) *CA`; `(*CA).Ensure(ctx) error`.
  - The root is P-384, CN `hortix-ca`, valid 3650 days. It is stored sealed under setting key `ca`, AAD `ca:hortix-ca`.
- Produces the remaining CA methods:
  - `(*CA).SignAgentCSR(csrPEM []byte, agentID uuid.UUID, name string) (certPEM []byte, cert *x509.Certificate, err error)`: CN `hortix-agent <name>`, URI SAN `urn:hortix:agent:<uuid>`, 90 days, client-auth EKU.
  - `(*CA).ServerCert(names []string) (tls.Certificate, error)`: server-auth EKU, 90 days, reissued when less than 1/3 of the validity remains.
  - `(*CA).Pool() *x509.CertPool`; `(*CA).CAPEM() []byte`; `(*CA).Pin() [32]byte` (sha256 of the CA DER).
  - `ca.AgentIDFromCert(c *x509.Certificate) (uuid.UUID, error)`.
  - `type Store interface { Setting(ctx, key string) ([]byte, bool, error); PutSetting(ctx, key string, v []byte) error }`.
- Produces: `enroll.Token{ID uuid.UUID; Secret []byte /*32*/; CAPin [32]byte}`; `enroll.Format(t) string` → `hxa1.<id>.<secret>.<pin>`; `enroll.Parse(s) (Token, error)`.
- Produces the `enroll.Service` methods (`New(db *sql.DB, now func() time.Time)`):
  - `CreateToken(ctx, maxUses int, ttl time.Duration, createdBy string) (Token, error)` (ttl > 0, maxUses ≥ 1)
  - `Claim(ctx, t Token, name string) (agentID uuid.UUID, err error)`: atomic, constant-time sha256 compare, `ErrTokenInvalid` for unknown, used up, expired or wrong secret
  - `RegisterCert(ctx, agentID, serial string, notAfter time.Time) error`
  - `Renew(ctx, agentID, oldSerial, newSerial string, notAfter time.Time) error`: revokes the old serial in the same transaction
  - `Revoke(ctx, agentID) error`
  - `AgentBySerial(ctx, serial string) (Agent, error)`: `ErrUnknownAgent` for unknown or revoked serials
  - `type Agent struct { ID uuid.UUID; Name, Version string; RevokedAt *time.Time; LastSeenAt *time.Time }`
- Migration `00002_agents.sql`:
  - `agents(id TEXT PK, name, version, enrolled_at, last_seen_at, revoked_at)`
  - `agent_certs(serial TEXT PK, agent_id, not_after, revoked_at)`
  - `enroll_tokens(id TEXT PK, secret_sha256 BLOB, max_uses, uses, expires_at, created_by, created_at, revoked_at)`
- Produces the CLI command `hortix token create [--max-uses N] [--ttl 24h]`. It opens the hub store in `<data_dir>/hub.db` with `HORTIX_SECRET_KEY`, runs `CA.Ensure` and prints the token. Defaults: `--max-uses 1`, `--ttl 24h`.

- [ ] **Step 1: Write failing tests:**
  - `TestCAEnsureIsStable`: a second Ensure keeps the same pin.
  - `TestSignAgentCSR`: SAN, EKU and validity; rejects an RSA CSR.
  - `TestTokenFormatParse`, table-driven over malformed inputs.
  - `TestClaim`, table-driven:
    - ok
    - second use of a maxUses=1 token
    - expired (clock advanced)
    - wrong secret
    - unknown id
    - 10 concurrent claims of a maxUses=3 token → exactly 3 succeed
  - `TestRenewRevokesOldSerial`.
  - `TestTokenCreateCommand`.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(ca): add internal CA, enrollment tokens and token command`.

### Task 5: Proto, codegen and the gRPC server for Enroll, Renew and stream auth

**Files:**
- Create: `proto/buf.yaml`, `proto/buf.gen.yaml`, `proto/hortix/agent/v1/agent.proto`.
- Generate and commit: `internal/agentpb/agent.pb.go`, `internal/agentpb/agent_grpc.pb.go`.
- Create: `internal/hubrpc/{server.go,auth.go,enroll.go}` and tests.
- Modify: `Makefile` (targets `proto-lint`, `proto-gen`), `.github/workflows/ci.yml` (job running `buf lint` plus a check that regenerating gives no diff).

**Interfaces:**
- Produces `service AgentService`:
  - `Enroll(EnrollRequest{token, csr_pem, name, version}) returns (EnrollResponse{cert_pem, ca_pem, agent_id})`
  - `Renew(RenewRequest{csr_pem}) returns (EnrollResponse)`
  - `AgentStream(stream AgentMessage) returns (stream HubMessage)`
- `AgentMessage` oneof `body`:
  - `Heartbeat{version, sent_at}`
  - `Inventory{repeated InventoryJob jobs; repeated Problem orphans}`; `InventoryJob{name; repeated InventoryMember members; repeated Problem problems}`; `InventoryMember{service, container, repeated string what, credential /* hortix.db.credential value, "" if none */}`; `Problem{container, label, message}`
  - `RunStarted{run_id, job, trigger, started_at}`
  - `RunResult{...}` (fields below)
  - `PolicyAck{revision}`
- `HubMessage` oneof `body`:
  - `Policy{revision, bytes payload /* EffectivePolicy proto */}`
  - `RunJob{job, request_id}`
  - `ResultAck{run_id}`
- `RunResult` fields:
  - `run_id`, `job`, `trigger` (enum `TRIGGER_SCHEDULE|TRIGGER_MANUAL`), `status` (enum `STATUS_OK|STATUS_FAILED|STATUS_PARTIAL|STATUS_SKIPPED_BUSY`)
  - `started_at`, `finished_at`, `archive_name`, `size_bytes`
  - `repeated Step steps{name, ok, message, duration_ms}`
  - `repeated TargetOutcome targets{target_id, uploaded, deleted_count, error}`
  - `repeated string warnings`, `repeated Problem problems`
  - `bytes manifest_json`, `error`
- `EffectivePolicy` fields:
  - `revision`, `repeated string recipients`, `timezone`
  - `repeated TargetSpec targets{id, name, type, S3Spec s3{endpoint, region, bucket, prefix, access_key, secret_key, path_style, insecure}}`
  - `repeated PolicySpec policies{id, name, schedule, repeated string target_ids, keep_last, keep_daily, keep_weekly, keep_monthly}`
  - `default_policy_id`, `map<string,string> assignments /* job → policy id */`, `repeated CredentialSpec credentials{id, user, password}`
- buf: v2 lint STANDARD with the same exceptions as Pulsix. Local plugins `protoc-gen-go` and `protoc-gen-go-grpc`, `opt: module=github.com/noixdev/hortix`.
- Produces: `hubrpc.NewServer(d Deps) *grpc.Server`.
  - `Deps{CA *ca.CA; Enroll *enroll.Service; Stream StreamHandler; Now func() time.Time}`.
  - TLS: `ClientAuth: tls.VerifyClientCertIfGiven`, server cert from `CA.ServerCert`, `grpc.MaxRecvMsgSize(16 << 20)`.
  - Every method except Enroll requires a client cert. The interceptor checks `CA.VerifyClient`, then `Enroll.AgentBySerial` → `codes.Unauthenticated`. It exposes `hubrpc.AgentFrom(ctx) (enroll.Agent, bool)`.
  - `type StreamHandler interface { Serve(ctx context.Context, a enroll.Agent, s agentpb.AgentService_AgentStreamServer) error }` (Task 7 implements it).
  - Enroll: Claim → SignAgentCSR → RegisterCert. Renew: client-cert authed → sign → Renew.

- [ ] **Step 1: Write failing tests** (in-process gRPC over `bufconn` with real TLS):
  - `TestEnrollIssuesCert`.
  - `TestEnrollRejectsBadToken`: returns `PermissionDenied` and never echoes the token.
  - `TestStreamWithoutCertUnauthenticated`.
  - `TestRevokedCertUnauthenticated`.
  - `TestRenewSwapsSerial`: the old cert now fails, the new one works.
- [ ] **Step 2: Run** → FAIL. **Step 3: Generate code** (`make proto-gen`, commit the output) **and implement.** **Step 4: Run** `go test ./internal/hubrpc && make proto-lint` → PASS.
- [ ] **Step 5: Commit** — `feat(hubrpc): add agent proto, enrollment and mTLS stream auth`.

### Task 6: Agent identity client

**Files:**
- Create: `internal/agent/{identity.go,enroll.go,dial.go}` and tests.

**Interfaces:**
- Produces: `agent.LoadIdentity(dir string) (*Identity, error)` (`os.ErrNotExist` if not enrolled); `(*Identity).AgentID() uuid.UUID`; `(*Identity).NeedsRenewal(now time.Time) bool` (less than 1/3 of the validity left); `(*Identity).TLSConfig(serverName string) *tls.Config`; `(*Identity).CacheKey() [32]byte` (HKDF per Global Constraints).
- Files `<dir>/agent/{agent.key,agent.crt,ca.pem,agent.json}` are written atomically: dir 0700, files 0600.
- Produces: `agent.Enroll(ctx, hubAddr, token, name, version string, dir string) (*Identity, error)`.
  - Uses a P-384 key and a CSR.
  - The first dial pins the CA to `Token.CAPin` (the verify callback compares sha256 of the presented CA DER) and writes `ca.pem` from the response only after the pin matches.
- Produces: `agent.Renew(ctx, conn *grpc.ClientConn, id *Identity) error`; `agent.Dial(ctx, hubAddr string, id *Identity) (*grpc.ClientConn, error)` (mTLS with the stored CA). The server name is the host part of hubAddr.

- [ ] **Step 1: Write failing tests** against a Task 5 server on `bufconn`:
  - `TestEnrollPinsCA`: a token with the wrong pin fails before any request is sent.
  - `TestEnrollPersistsIdentity`: checks file modes and that a reload gives the same AgentID.
  - `TestNeedsRenewal`, table-driven over clock offsets.
  - `TestRenewReplacesCert`.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(agent): enroll, persist and renew the agent identity`.

### Task 7: Stream registry, heartbeat and inventory

**Files:**
- Create: `internal/hubrpc/stream.go`, `internal/hubrpc/registry.go` and tests.
- Create: `internal/hub/inventory.go` and its test.
- Create: `internal/agent/stream.go` and its test.
- Create: `internal/store/migrations/00003_inventory.sql`.

**Interfaces:**
- Produces: `hubrpc.NewRegistry() *Registry`; `(*Registry).Push(agentID uuid.UUID, m *agentpb.HubMessage) error` (`ErrAgentOffline` if no live stream); `(*Registry).Online(agentID) bool`; `(*Registry).Cut(agentID)`.
  - At most 2 live streams per agent. A third connection ends the oldest with `ResourceExhausted` "superseded by a newer stream".
  - Push goes to the newest stream.
- Produces: `hubrpc.NewStreamHandler(reg *Registry, sink Sink, now func() time.Time) StreamHandler`.
  - `type Sink interface { Seen(ctx, agentID uuid.UUID, version string, at time.Time) error; Inventory(ctx, agentID uuid.UUID, inv *agentpb.Inventory) error; RunStarted(ctx, agentID uuid.UUID, m *agentpb.RunStarted) error; RunResult(ctx, agentID uuid.UUID, m *agentpb.RunResult) error; PolicyAck(ctx, agentID uuid.UUID, revision string) error; OnConnect(ctx, agentID uuid.UUID) error }`.
  - Every heartbeat calls `Seen`. `OnConnect` lets Task 10 push the current policy. After `RunResult` succeeds, the hub sends `ResultAck`.
  - Task 16 composes the production `hub.Sink` from `hub.Inventory` (this task: `Seen`, `Inventory`), `hub.PolicyPusher` (Task 10: `OnConnect`, `PolicyAck`) and `runs.Service` (Task 12: `RunStarted`, `RunResult`). Tests use fakes for the parts a task does not own.
- Produces: `hub.Inventory{DB *sql.DB; Now func() time.Time; OnChange func(ctx context.Context, agentID uuid.UUID)}` implementing `Seen` and `Inventory`. `OnChange` fires when the job set or a job's credential references change; Task 16 wires it to `PolicyPusher.PushAgent`.
  - `enroll.Service.Revoke` calls `Registry.Cut` through a hook: `enroll.Service.SetRevokeHook(func(uuid.UUID))`.
- Produces: `agent.RunStream(ctx, dial func(ctx) (*grpc.ClientConn, error), h Handler, opts StreamOptions) error`. It loops until ctx is done.
  - Backoff 1s, doubling to 60s, minus random jitter up to 50%; reset after a session that lasted more than 60s.
  - Heartbeat every `opts.Heartbeat` (default 30s, min 5s).
  - `type Handler interface { OnConnect(send func(*agentpb.AgentMessage) error) error; OnMessage(m *agentpb.HubMessage) error }`.
- Migration `00003_inventory.sql`: `jobs(agent_id, name, inventory_json, problems_json, first_seen, last_seen, PRIMARY KEY(agent_id,name))`, `orphans(agent_id PK, problems_json, updated_at)`. A job that disappears from the inventory is kept with `last_seen` frozen. It is not deleted.

- [ ] **Step 1: Write failing tests:**
  - `TestRegistryThirdStreamSupersedesOldest`.
  - `TestPushOffline`.
  - `TestRevokeCutsLiveStream`.
  - `TestHeartbeatUpdatesLastSeen`.
  - `TestInventoryUpsertsJobs`: a job that is gone keeps its row.
  - `TestInventoryOnChange`: fires on a new job or a changed credential reference, not on an identical inventory.
  - `TestAgentReconnectBackoff`: fake dialer and injected clock and sleeper; asserts the 1, 2, 4 … 60 sequence within the jitter bounds.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(hubrpc): add agent stream registry, heartbeat and inventory`.

### Task 8: Catalog — targets, policies, config reconcile

**Files:**
- Create: `internal/catalog/{catalog.go,targets.go,policies.go,reconcile.go}` and tests.
- Create: `internal/store/migrations/00004_catalog.sql`.

**Interfaces:**
- Produces: `catalog.New(db *sql.DB, box *secretbox.Box, now func() time.Time) *Catalog`.
- Types:
  - `Target{ID, Name, Type string; S3 S3Settings; Managed, ConfigRemoved bool; CreatedAt, UpdatedAt time.Time}`.
  - `S3Settings{Endpoint, Region, Bucket, Prefix string; PathStyle, Insecure bool; AccessKey, SecretKey string /* write-only */}`.
  - Secrets are sealed with AAD `target:<id>:<field>`.
  - `Policy{ID, Name, Schedule string; TargetIDs []string; Retention retention.Policy; Default, Managed, ConfigRemoved bool}`.
- Methods: `ListTargets`, `GetTarget`, `CreateTarget`, `UpdateTarget`, `DeleteTarget`, `DuplicateTarget(ctx, id, newName)`, and the same set for policies, plus `SetDefaultPolicy(ctx, id)`.
- Errors:
  - `ErrManaged{Path string}`: update, delete or set-default on a managed item, or set-default while the current default is managed.
  - `ErrInUse{Refs []string}`: deleting a target used by a policy (refs are policy names), or a policy that is the default or assigned to jobs (refs are `<agent name>/<job>`).
  - `ErrNotFound`, `ErrInvalid` (same rules as `config.Validate`).
- Produces credentials: `Credential{ID, User string; Managed, ConfigRemoved bool}`. The password is write-only and sealed with AAD `credential:<id>`. Methods `ListCredentials`, `CreateCredential(ctx, id, user, password string)`, `UpdateCredential`, `DeleteCredential`. Delete returns `ErrInUse` while a job's latest inventory references the id (refs `<agent name>/<job>`). Managed rules as for targets.
- Produces jobs: `Job{AgentID uuid.UUID; AgentName, Name string; PolicyID *string; Inventory *agentpb.InventoryJob; FirstSeen, LastSeen time.Time}`; `ListJobs(ctx) ([]Job, error)`; `GetJob(ctx, agentID uuid.UUID, name string) (Job, error)` (`ErrNotFound`); `AssignPolicy(ctx, agentID uuid.UUID, job string, policyID *string) error` (nil = default; unknown policy → `ErrNotFound`).
- Produces: `(*Catalog).Reconcile(ctx, f config.File) (warnings []string, err error)`. It runs in one transaction:
  - upsert managed targets, policies and credentials by id (rename keeps the id)
  - apply the file's `default: true`
  - managed items missing from the file: delete them if unreferenced, otherwise set `config_removed=1` and add a warning `target <id> removed from config but still used by <refs>`
  - stored secrets are only replaced when the file value differs
- Produces: `(*Catalog).Effective(ctx, agentID uuid.UUID, recipients []string, timezone string) (*agentpb.EffectivePolicy, error)`.
  - It includes the default policy, every policy assigned to one of this agent's jobs, the targets they reference, and only the credentials referenced by this agent's latest inventory. Secrets are in plain text.
  - `revision` = hex sha256 of the deterministically marshalled message with the revision field empty.
- Migration `00004_catalog.sql`: `targets`, `policies`, `policy_targets(policy_id, target_id, position)`, `credentials`, and `job_policies(agent_id, job, policy_id REFERENCES policies(id) ON DELETE RESTRICT, PRIMARY KEY(agent_id, job))` (SQLite cannot add a foreign key to the existing `jobs` table).

- [ ] **Step 1: Write failing tests:**
  - `TestTargetCRUD`: create, rename, duplicate (copy is unmanaged with a new UUID) and delete.
  - `TestDeleteTargetInUse`: `ErrInUse` lists the policy names.
  - `TestManagedIsReadOnly`: update, delete and set-default → `ErrManaged`; duplicate works.
  - `TestReconcile`, table-driven:
    - first apply
    - rename keeps references
    - unreferenced removal is deleted
    - referenced removal is kept and flagged with a warning
    - default switch
    - secret unchanged → no reseal (`updated_at` stable)
  - `TestEffectiveIsDeterministic`: same input gives the same revision, and changing the schedule changes it.
  - `TestEffectiveCredentialsScoped`: only credentials referenced by this agent's inventory.
  - `TestAssignPolicy`.
  - `TestDeleteCredentialInUse`.
  - `TestSecretsSealedAtRest`: raw DB bytes contain neither the target secret nor a credential password.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(catalog): manage targets and policies with config reconcile`.

### Task 9: Hub encryption key

**Files:**
- Create: `internal/hubkey/hubkey.go` and its test.

**Interfaces:**
- Produces: `hubkey.Ensure(ctx, st *store.Store, box *secretbox.Box) (Key, error)`. On first call it generates an X25519 identity (spec §6.3).
  - Stores the recipient under setting `hubkey.recipient` and the sealed identity under `hubkey.identity` (AAD `hubkey`).
  - Sets `hubkey.shown=false`.
- Produces: `Key{Recipient string}`; `hubkey.Recipients(ctx, st, extra []string) ([]string, error)` returns the hub recipient plus the config `encryption.recipients`, de-duplicated and sorted.
- Produces: `hubkey.RevealOnce(ctx, st, box) (identity string, err error)`. It returns the identity while `hubkey.shown` is false, then sets it true. Later calls return `ErrAlreadyShown`.
- Produces: `hubkey.Identity(ctx, st, box) (age.Identity, error)` for Plan 5 restores, and `hubkey.Forget(ctx, st) error` for `keep_private_key: false`. After `Forget` the identity is gone; RevealOnce and Identity return `ErrNotKept`.

- [ ] **Step 1: Write failing tests:** `TestEnsureStable`, `TestRevealOnce`, `TestRecipientsMergeConfig`, `TestForget`, `TestIdentitySealed` (raw bytes do not contain `AGE-SECRET-KEY`).
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(hubkey): generate and keep the hub encryption key`.

### Task 10: Policy push and the agent policy cache

**Files:**
- Create: `internal/hub/policy.go` and its test (the Sink implementation for OnConnect and PolicyAck, plus a `PushPolicies` fan-out).
- Create: `internal/agent/policycache.go` and its test.
- Create: `internal/store/migrations/00005_policy_acks.sql`.

**Interfaces:**
- Produces: `hub.PolicyPusher{Catalog; Registry; Recipients func(ctx) ([]string, error); Timezone func(agentID) string}`.
  - `(*PolicyPusher).PushAgent(ctx, agentID) error` computes Effective and pushes it if the revision differs from the last acked one.
  - `(*PolicyPusher).PushAll(ctx) error` is called after every catalog mutation and every reconcile.
  - OnConnect always pushes.
- Migration `00005_policy_acks.sql`: `agents.policy_revision_acked`.
- Produces: `agent.PolicyCache{Dir string; Key [32]byte}`; `Save(p *agentpb.EffectivePolicy) error` (AES-GCM, AAD `policy-cache`, file `<dir>/agent/policy.bin`, 0600, atomic); `Load() (*agentpb.EffectivePolicy, error)` (`os.ErrNotExist` if there is none).
- Produces: `agent.ResolvePolicy(p *agentpb.EffectivePolicy, job string) (*agentpb.PolicySpec, bool)`. It returns the assignment, otherwise the default, otherwise false (job not scheduled).

- [ ] **Step 1: Write failing tests:**
  - `TestPushOnConnect`.
  - `TestPushSkipsAckedRevision`.
  - `TestPushAllAfterTargetUpdate`.
  - `TestPolicyCacheRoundTrip`.
  - `TestPolicyCacheEncrypted`: the file does not contain the target secret.
  - `TestPolicyCacheWrongKey`.
  - `TestResolvePolicy`, table-driven: assigned, default, none.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(agent): receive, cache and resolve the effective policy`.

### Task 11: Agent scheduler, executor and outbox (incl. standalone mode)

**Files:**
- Create: `internal/agent/{scheduler.go,executor.go,outbox.go,standalone.go}` and tests.

**Interfaces:**
- Produces: `agent.Executor{Engine dockerx.Engine; ScratchDir, AgentID, AgentName, HelperImage string; Targets func(spec *agentpb.TargetSpec) (target.Target, error); Now func() time.Time}`.
- `(*Executor).Run(ctx, job discovery.Job, pol *agentpb.PolicySpec, p *agentpb.EffectivePolicy, trigger agentpb.Trigger) *agentpb.RunResult`. It takes the job lock (`backup.LockJob`):
  - `ErrJobBusy` → status `SKIPPED_BUSY`, no run.
  - Otherwise `backup.NewRunner` + `jobrun.Execute`, with recipients from p and the policy's targets and retention.
  - It maps the outcome:
    - `OK`: every target uploaded
    - `PARTIAL`: at least one target uploaded and at least one failed
    - `FAILED`: anything else
  - Problems from discovery go into `problems`, with `SkipRetention` when there are any (Plan 1 I5 rule).
  - `run_id` is a new UUIDv4.
  - `backup.Options.Lookup` resolves `hortix.db.credential` ids from `p.credentials`. An unknown id → error `credential <id> is not available on this agent`; the password never appears in an error.
- Produces: `agent.Scheduler{Discover func(ctx) ([]discovery.Job, []discovery.Problem, error); Policy func() *agentpb.EffectivePolicy; Exec func(ctx, job discovery.Job, pol *agentpb.PolicySpec, trigger agentpb.Trigger); Clock Clock}`.
  - `(*Scheduler).Run(ctx) error` rediscovers every `discovery_interval` and computes each job's next fire time with the robfig standard parser in the policy's timezone (`time.LoadLocation`).
  - Each job runs in its own goroutine. A job never runs twice at once, through the lock.
  - `(*Scheduler).RunNow(job string) error` returns `ErrUnknownJob` for an unknown job.
  - The next fire is always computed from the scheduled time, so runs are not caught up after downtime.
  - `type Clock interface { Now() time.Time; After(d time.Duration) <-chan time.Time }`.
- Produces: `agent.Outbox{Dir string}` with files `<dir>/agent/outbox/<run_id>.pb`, 0600. Methods: `Put(r *agentpb.RunResult) error`, `Pending() ([]*agentpb.RunResult, error)` (oldest first), `Ack(runID string) error`.
- Produces: `agent.StandalonePolicy(f config.File) (*agentpb.EffectivePolicy, error)`. It builds the EffectivePolicy straight from the config file (targets, policies, default, `encryption.recipients`, `agent.timezone`). In standalone mode the outbox is not used; results are logged as one JSON line per run on stdout.

- [ ] **Step 1: Write failing tests** with a fake clock, dockerxfake and targetfake:
  - `TestSchedulerFiresOnCron`: `*/5 * * * *` fires at :05 and :10, not before.
  - `TestSchedulerTimezone`: `0 3 * * *` in `Europe/Berlin` fires at 02:00Z in summer.
  - `TestSchedulerNoCatchUp`.
  - `TestRunNowUnknownJob`.
  - `TestBusyJobSkipped`: the lock is held → `SKIPPED_BUSY`.
  - `TestExecutorStatusMapping`, table-driven: all ok, one of two targets failed, backup failed.
  - `TestProblemsSkipRetention`.
  - `TestCredentialLookup`.
  - `TestOutboxOrderAndAck`.
  - `TestStandalonePolicyFromFile`.
  - `TestNewJobUsesCachedDefault`: no hub, cached default policy → it is scheduled.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(agent): schedule jobs locally and buffer results`.

### Task 12: Hub run ingestion and run-now

**Files:**
- Create: `internal/runs/{runs.go,ingest.go}` and tests.
- Create: `internal/store/migrations/00006_runs.sql`.
- Create: `internal/agent/session.go` and its test (the agent-side Handler that wires stream, scheduler, outbox and policy cache).

**Interfaces:**
- Migration `00006_runs.sql`: `runs(id TEXT PK, agent_id, job, trigger, status, started_at, finished_at, archive_name, size_bytes, result_pb BLOB, received_at)`, indexed on `(agent_id, job, started_at DESC)`.
- Produces: `runs.Service{DB; Now}`:
  - `RunStarted(ctx, agentID, m)` inserts a `running` row if none exists.
  - `RunResult(ctx, agentID, m)` upserts by `run_id`. A duplicate delivery is a no-op and returns nil, so the hub still acks.
  - `List(ctx, Filter{AgentID *uuid.UUID; Job string; Limit int; Before time.Time}) ([]Run, error)`.
  - `Get(ctx, id) (Run, *agentpb.RunResult, error)`.
  - `LastPerJob(ctx) (map[JobKey]Run, error)`.
- Produces: `runs.RunNow(reg *hubrpc.Registry, agentID uuid.UUID, job string) (requestID string, err error)`. It returns `hubrpc.ErrAgentOffline` if the agent has no live stream. The caller checks that the job exists.
- Produces the agent session: on connect it sends Inventory, then every pending outbox result; it deletes an outbox entry on `ResultAck`. It saves the cache on `Policy`, swaps the scheduler's policy and sends `PolicyAck`. On `RunJob` it calls `Scheduler.RunNow` with trigger MANUAL. When a run finishes it writes the result to the outbox first, then sends it.

- [ ] **Step 1: Write failing tests:**
  - `TestRunResultIdempotent`: the same run_id twice gives one row, and both calls are acked.
  - `TestRunStartedThenResult`.
  - `TestLastPerJob`.
  - `TestRunNowOffline`.
  - `TestSessionFlushesOutboxOnConnect`: 3 pending results are delivered in order and removed only after their ack.
  - `TestSessionSurvivesDisconnectMidFlush`: an unacked result is resent once after the reconnect, and the hub stores one row.
  - `TestSessionAppliesPolicy`.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(runs): ingest run results idempotently and trigger run-now`.

### Task 13: Auth — users, sessions, setup, roles

**Files:**
- Create: `internal/auth/{password.go,users.go,sessions.go,setup.go,middleware.go}` and tests.
- Create: `internal/store/migrations/00007_auth.sql`.

**Interfaces:**
- Migration `00007_auth.sql`: `users(id TEXT PK, username UNIQUE, password_hash, role, managed, created_at, disabled_at)`, `sessions(id_sha256 BLOB PK, user_id, created_at, expires_at)`, `audit(id INTEGER PK, at, actor, action, object, detail_json)`.
- Produces: `auth.HashPassword(pw string) (string, error)`; `auth.CheckPassword(hash, pw string) (bool, error)`. The params are in Global Constraints, the format is PHC, and the comparison is constant-time.
- Produces: `auth.Service{DB; Now}`:
  - `Login(ctx, username, pw string) (token string, u User, err error)`: 32-byte random token; only its sha256 is stored; a wrong user or password → `ErrBadCredentials` after the same work factor.
  - `Session(ctx, token) (User, error)`: sliding expiry 12h.
  - `Logout(ctx, token) error`.
  - `CreateUser`, `ListUsers`.
  - `ReconcileUsers(ctx, users []config.User) error`: config users are `managed`; their password is updated only when the new value does not verify against the stored hash.
- Produces: `auth.Setup{Store; Service}`:
  - `NeedsSetup(ctx) bool` is true while there are zero users.
  - `SetupToken(ctx) (string, error)` creates a 32-byte random token once (setting `setup.token`). The hub logs it at start while setup is needed.
  - `Complete(ctx, token, username, pw string) error` is single-use, refuses when users already exist, and creates an admin.
- Produces middleware:
  - `auth.Require(role Role) func(http.Handler) http.Handler`: `401` without a session, `403` for the wrong role. `admin` includes `viewer`.
  - `auth.UserFrom(ctx) (User, bool)`.
  - `auth.Audit(ctx, actor, action, object string, detail any) error`: detail must never carry secrets; the callers in Tasks 14 and 15 pass redacted structs.

- [ ] **Step 1: Write failing tests:**
  - `TestPasswordRoundTrip`.
  - `TestLoginTimingSameWork`: an unknown user still runs argon2; verified through a counter seam, not wall time.
  - `TestSessionSlidingExpiry`.
  - `TestSetupOnceWithToken`, table-driven: wrong token, second call, users already present.
  - `TestReconcileUsersKeepsHashIfUnchanged`.
  - `TestRequireRoles`.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(auth): add local users, sessions, setup token and roles`.

### Task 14: REST API — session, agents, jobs, runs, key, reload

**Files:**
- Create: `internal/api/{api.go,errors.go,session.go,agents.go,jobs.go,runs.go,system.go}` and tests.

**Interfaces:**
- Produces: `api.New(d Deps) http.Handler`. It uses chi and humachi, mounts everything under `/api/v1`, wraps it in `http.NewCrossOriginProtection`, and serves the OpenAPI document at `/api/openapi.json`. Errors are RFC 9457 problem JSON.
- `Deps{Auth *auth.Service; Setup *auth.Setup; Enroll *enroll.Service; Catalog *catalog.Catalog; Runs *runs.Service; Registry *hubrpc.Registry; Pusher *hub.PolicyPusher; HubKey HubKeyAPI; Reload func(ctx) ([]string, error); PublicURL string; Now func() time.Time}`.
- Endpoints (role in brackets; `viewer` covers read-only GETs):
  - `GET /setup/status` (public) → `{needed}`
  - `POST /setup` (public) `{token, username, password}`
  - `POST /session` (public) `{username, password}`: sets the cookie
  - `DELETE /session`; `GET /session` [viewer] → `{username, role}`
  - `GET /agents` [viewer] → `{id, name, version, online, last_seen_at, revoked}`
  - `POST /agents/tokens` [admin] `{max_uses, ttl}` → `{token, expires_at}`
  - `DELETE /agents/{id}` [admin]: revoke
  - `GET /jobs` [viewer] → per job: agent, name, policy id (null = default), last run, problems
  - `GET /jobs/{agent}/{job}` [viewer]
  - `PUT /jobs/{agent}/{job}/policy` [admin] `{policy_id|null}` → pushes the policy
  - `POST /jobs/{agent}/{job}/run` [admin] → `202 {request_id}`, `404` for an unknown job, `409 {"detail":"agent offline"}`
  - `GET /runs?agent=&job=&limit=&before=` [viewer]; `GET /runs/{id}` [viewer] (full result including steps)
  - `GET /encryption/recipients` [viewer]
  - `POST /encryption/reveal` [admin] → identity once, then `410`
  - `POST /config/reload` [admin] → `{warnings}`
  - `GET /audit?limit=&before=` [admin]
  - `GET /status` (public) → `{version, agents_online, agents_total}`
- Every mutating endpoint writes an audit row.

- [ ] **Step 1: Write failing tests** with `httptest` and real Store, Auth and Catalog; fakes for Registry and HubKey:
  - `TestSetupFlow`.
  - `TestLoginLogout`.
  - `TestViewerCannotMutate`: a table over every mutating route returns `403`.
  - `TestCrossOriginRejected`: a POST with `Sec-Fetch-Site: cross-site` is rejected.
  - `TestRunNowStatuses`: `202`, `404`, `409`.
  - `TestRevealOnce`.
  - `TestReloadReturnsWarnings`.
  - `TestAuditWritten`.
  - `TestNoSecretsInResponses`: walks every GET response for the seeded target secret and the identity.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(api): add session, agents, jobs, runs and system endpoints`.

### Task 15: REST API — targets, policies and credentials management

**Files:**
- Create: `internal/api/{targets.go,policies.go,credentials.go}` and tests.

**Interfaces:**
- Target endpoints:
  - `GET /targets` [viewer] → `{id, name, type, s3:{endpoint, region, bucket, prefix, path_style, insecure, access_key_set, secret_key_set}, managed, config_removed, used_by:[policy names]}`
  - `POST /targets` [admin] → `201 {id}`
  - `GET /targets/{id}` [viewer]
  - `PUT /targets/{id}` [admin]: an omitted or empty secret keeps the stored one; rename = a new `name`
  - `DELETE /targets/{id}` [admin]
  - `POST /targets/{id}/duplicate` [admin] `{name}` → `201 {id}`
- Policy endpoints: the same set, plus `POST /policies/{id}/default` [admin]. The policy body is `{name, schedule, target_ids, retention:{keep_last, keep_daily, keep_weekly, keep_monthly}}`.
- Credential endpoints: `GET /credentials` [viewer] → `{id, user, password_set, managed, config_removed, used_by}`; `POST /credentials` [admin] `{id, user, password}` (the id must match the config id pattern, because labels reference it); `PUT /credentials/{id}`, `DELETE /credentials/{id}` [admin].
- Error mapping:
  - `catalog.ErrManaged` → `409 {"detail":"managed by config file <path>"}`
  - `ErrInUse` → `409 {"detail":"in use", "refs":[…]}`
  - `ErrInvalid` → `422`; `ErrNotFound` → `404`
- Every successful mutation calls `Pusher.PushAll` and writes an audit row; the detail never holds secrets.

- [ ] **Step 1: Write failing tests:**
  - `TestTargetLifecycle`: create → rename → duplicate → delete.
  - `TestTargetSecretWriteOnly`.
  - `TestDeleteInUseListsRefs`.
  - `TestManagedTarget409`.
  - `TestPolicyDefaultSwitch`.
  - `TestManagedDefaultBlocksSwitch`.
  - `TestInvalidCron422`.
  - `TestCredentialPasswordWriteOnly`.
  - `TestMutationPushesPolicy`: the fake pusher counts calls.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `feat(api): manage targets, policies and credentials`.

### Task 16: Hub, agent and all-in-one commands, deployment, e2e

**Files:**
- Create: `internal/hub/hub.go` and its test (process wiring).
- Create: `internal/cli/{hubcmd.go,agentcmd.go,allinone.go}` and tests.
- Create: `deploy/compose/{hub.yml,agent.yml,all-in-one.yml,hortix.example.yml}`.
- Create: `e2e/hub_test.go`, `e2e/standalone_test.go`.
- Modify: `Dockerfile` (`EXPOSE 8080 8443`), `CLAUDE.md` (package map).

**Interfaces:**
- Produces: `hub.Run(ctx, f config.File, d Deps) error`. Startup order:
  1. parse `HORTIX_SECRET_KEY` (required)
  2. open the store at `<data_dir>/hub.db`
  3. `CA.Ensure`, `hubkey.Ensure`; with `keep_private_key: false` call `Forget` once the key has been revealed
  4. `Catalog.Reconcile` and `ReconcileUsers`
  5. log the setup token if setup is needed
  6. start gRPC on `grpc_listen` with a server cert for the host of `grpc_public_addr`
  7. start HTTP on `listen`

  SIGHUP and `POST /config/reload` → reload the file → Reconcile → PushAll. Graceful shutdown on ctx cancel.
- Produces the agent command `hortix agent`:
  - With `agent.hub_url` set: load the identity, or enroll with `agent.enroll_token` (a missing token while not enrolled is an error naming `HORTIX_ENROLL_TOKEN`). Renew when due (checked hourly). Run the stream session and the scheduler from the cached policy.
  - Without `hub_url`: standalone with `StandalonePolicy`. A file with no policies → error `standalone agent needs at least one policy in <path>`.
- Produces `hortix all-in-one`: the hub plus an embedded agent. The agent gets a cert directly from `CA.SignAgentCSR` for agent name `local` (persisted, so it enrolls only once) and dials the hub's own gRPC listener on loopback. The code path is the same as a remote agent.
- Agent name default: the hostname. The helper image follows the Plan 1 rules.

- [ ] **Step 1: Write failing tests:**
  - `TestHubStartsAndServesStatus`: temp dir, random ports.
  - `TestAgentRequiresTokenWhenNotEnrolled`.
  - `TestStandaloneNeedsPolicy`.
  - `TestReloadOnSIGHUP`: the signal is delivered through an injected channel.
- [ ] **Step 2: Write e2e** `TestHubAgentRoundTrip` (tag `e2e`; real Docker, the `hortix:dev` image, MinIO via testcontainers, the Plan 1 MinIO image). Network setup:
  - Create one Docker network with `network.New`; attach MinIO to it with the alias `minio`.
  - Hub and agent containers both run on this network. The agent gets the docker socket.
  - The S3 endpoint in the hub config is `minio:9000`; the agent dials the hub as `hub:8443`.

  Test steps:
  1. Start the hub container from the `hortix:dev` image with `command: hub`, mounting a config file that declares the S3 target and a default policy `*/1 * * * *` with `keep_last: 2`.
  2. `docker exec hub hortix token create` gives a token.
  3. Start the agent container with that token, next to a labeled MariaDB container (`hortix.job=e2e`).
  4. Wait until `GET /api/v1/agents` shows the agent online. Login uses a config-declared admin whose password comes from `password_file`.
  5. `POST /api/v1/jobs/{agent}/e2e/run` → 202.
  6. Poll `GET /api/v1/runs` until the status is `ok`; the archive is in MinIO under `<agent-id>/e2e/`.
  7. Stop the hub, wait for the next scheduled minute, start the hub again: the buffered run arrives, and there is exactly one row per run_id.
  8. `DELETE /api/v1/agents/{id}`: the agent goes offline and stays offline.
- [ ] **Step 3: Write e2e** `TestStandaloneAgent`: an agent container with a config file and no hub URL, default policy `*/1 * * * *`. An archive appears in MinIO within 150s.
- [ ] **Step 4: Run** `make lint test test-integration && make image && make test-e2e` → all PASS.
- [ ] **Step 5: Commit** — `feat(hub): add hub, agent and all-in-one modes with deployment examples`.
