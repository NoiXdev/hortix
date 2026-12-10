# Hortix Plan 5: Restore from the UI, Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An admin restores a backup from the hub UI: all of an archive or chosen entries, onto the original host or another host with the same job. The restore runs with a confirmation, a safety backup, live progress, notifications and an audit entry.

**Architecture:**
- **The agent restores; the hub orchestrates.** The existing engine (`internal/restore`: plan, preflight, restorer) runs on the target agent, driven by new hub→agent messages on the existing mTLS stream. The hub never decrypts an archive.
- **A restore is a hub record.** It goes through `planning → planned → running → finished | failed | interrupted`.
  - **Planning:** the hub sends `RestorePlan`. The agent maps the manifest onto its own containers (`restore.BuildPlan` + `restore.Describe`) and answers with the confirmation lines.
  - **Start:** after the admin confirms, the hub sends `RestoreRun`. The agent downloads, verifies, makes the safety backup, restores and reports progress, then the result.
  - **Result:** it goes through a small restore outbox on the agent, so it survives a disconnect.
- **Archive list.** The hub reads it directly from the targets: listing only, through `target.FromSpec` built from catalogue targets. It is cross-checked with run history. Manifests come from run history (`RunResult.manifest_json`) or from a restore's safety backup. When neither has one, the target agent reads the manifest at plan time, which needs the key.
- **Key.** It is the hub key when the hub keeps it; otherwise the admin uploads the key file in the wizard. It travels in memory in the one message that needs it and is never stored, logged, audited or echoed.

**Tech Stack:** Go 1.27, the existing proto/gRPC, huma and SQLite store, the React SPA from Plan 3, `filippo.io/age`. No new dependencies.

**Spec:**
- `docs/specs/2026-12-09-hortix-plan-5-restore-ui-design.md`, approved by the owner.
- Main spec `docs/specs/2026-12-08-hortix-design.md`: §6.3 (key handling), §7 (restore), §8 (job page, restore wizard).

**Builder calls**, which the short design left open:
- **Restore storage:** an own `restores` table, not run rows.
- **Manifest source:** run history, then the safety backups, then the agent reading it. A head read is impossible: the manifest is the last tar member, behind age and zstd.
- **Same job name only:** the target host must have the same job name. The CLI's `--from-job` stays CLI-only.
- **Whole-job safety backup:** the safety backup covers the whole job, not only the affected entries, as the CLI already does. It is a superset and needs no new code.
- **Pre-restore retention:** unchanged. Pre-restore archives are kept outside GFS and deleted after 7 days by the job's next normal run.
- **No cancel:** a started restore runs to its end. The spec's "cancel" message stays out of v1.

**Plan series:** Plans 1–4 are done. **Plan 5 (this): restore from the UI.** Plan 6: docs, website, v1.0.

## Global Constraints

- **Conventions from Plans 3 and 4 apply:**
  - Conventional Commits; `CGO_ENABLED=0`.
  - `/api/v1` with the committed `schema.d.ts` (`make api-gen` after an API change, `make proto-gen` after a proto change).
  - en/de catalogues with key parity, German in the Sie-form.
  - Status colours; roles: admin writes, viewer reads.
  - Problem-JSON errors whose 409 detail strings the web matches.
  - The clock is injected (`Now func() time.Time`); no `time.Sleep` in tests.
  - Additive goose migrations; the next number is `00015`.
  - Errors are wrapped with context; files stay under about 400 lines; tests are table-driven.
- **Secrets:**
  - The age identity (hub key or uploaded key) is never written to the store, a log line, an audit detail, an API response, an error message or a file on the agent.
  - On the agent it lives in memory for the duration of one `RestorePlan`/`RestoreRun` handling only.
- **Roles:** only admins plan or start a restore; viewers see archives, restore history and restore progress.
- **One operation per job:**
  - The agent holds `backup.LockJob(<scratch>, <job>)` for the whole restore, safety backup included.
  - A busy job fails the restore with "job <job> is busy; nothing was changed", before any change.
  - The hub refuses a second active restore of the same (target agent, job) with 409.
- **Fixed values:**

  | What | Value |
  |---|---|
  | Restore states | `planning`, `planned`, `plan_failed`, `running`, `finished`, `failed`, `interrupted` |
  | Progress stages | `download`, `verify`, `safety_backup`, `stop`, `restore_entry` (detail = entry path), `start` |
  | Planning expiry | a restore still `planning` after 15 min reads as `plan_failed`, error "the host did not answer" |
  | Target listing | timeout 30 s per target, targets listed concurrently |
  | UI polling | every 2 s while a restore is `planning` or `running`, otherwise the usual 15 s |
  | Notification dedupe key | `restore:<restore-id>` |
  | Audit action | `restore.start`, object `<target-agent-id>/<job>` |
  | Pre-restore TTL | 7 days (existing `retention.PreRestoreTTL`) |

- **Confirmation:** the admin types the job name; the API checks it (`confirm` must equal the job name, else 422).

## Review Focus

1. **The agent restarts or disconnects mid-restore.**
   - The hub must not show `running` forever. After reconnect, a restore the agent no longer has in flight becomes `interrupted`, with the error "the host restarted during the restore; containers may be stopped, check the host".
   - A result buffered before the reconnect is honoured, not overwritten by `interrupted`. *(Task 3: `TestSessionReportsRestoresOnConnect`; Task 5: `TestInFlightAfterResults`.)*
2. **The hub doesn't keep its key, and the archive's manifest is unknown.**
   - The wizard asks for the key, and planning works with it.
   - The key appears in no store row, log line, audit detail or response. *(Task 5: `TestIdentityNeverStored`; Task 6: `TestRestoreKeyNeverEchoed`.)*
3. **`RestoreRun` is delivered twice** (a push timeout then a retry, or a reconnect). The restore runs once; a second delivery after the result re-sends the buffered result. *(Task 3: `TestRestoreRunIsIdempotent`.)*
4. **The target host lacks some of the archive's services.**
   - The unmapped entries are listed and skipped.
   - If nothing maps, the plan fails with "nothing to restore", not with an empty confirmation. *(Task 2: `TestPlanUnmapped`, `TestPlanNothingMaps`.)*
5. **A backup is running when the restore starts, or the schedule fires during a restore.**
   - The restore fails with "job <job> is busy; nothing was changed" without touching a container.
   - A backup during a restore is `skipped_busy`. *(Task 2: `TestRunBusyJob`; Task 9 e2e asserts no backup row overlaps the restore.)*

---

### Task 1: Protocol, shared target builder, progress hook

**Files:**
- Modify:
  - `proto/hortix/agent/v1/agent.proto`
  - generated `internal/agentpb/*` (`make proto-gen`)
  - `internal/restore/restorer.go`
  - `internal/cli/agentrun.go`
  - `internal/catalog/effective.go`
- Create: `internal/target/spec.go`.
- Test:
  - `internal/target/spec_test.go`
  - `internal/restore/restorer_test.go`
  - `internal/catalog/effective_test.go`

**Interfaces:**
- **Proto, new messages:**
  - `RestoreSelection{bool all=1; repeated string paths=2; bool include_globals=3}`
  - `RestoreSource{TargetSpec target=1; string archive_key=2; bytes manifest_json=3}` — an empty manifest means the agent reads it.
  - `RestorePlan{string restore_id=1; string job=2; RestoreSource source=3; RestoreSelection selection=4; bytes identity=5}`
  - `RestoreRun{string restore_id=1; string job=2; RestoreSource source=3; RestoreSelection selection=4; bytes identity=5}`
  - `RestorePlanned{string restore_id=1; bytes manifest_json=2; repeated string lines=3; repeated string stop=4; repeated string unmapped=5; string error=6}`
  - `RestoreProgress{string restore_id=1; string stage=2; string detail=3; google.protobuf.Timestamp at=4}`
  - `RestoreResult{string restore_id=1; bool ok=2; string error=3; string safety_archive_key=4; bytes safety_manifest_json=5; bool containers_left_stopped=6; google.protobuf.Timestamp started_at=7; google.protobuf.Timestamp finished_at=8}`
  - `RestoreAck{string restore_id=1}`
  - `RestoresInFlight{repeated string restore_ids=1}`
- **Proto, oneof additions:**
  - `HubMessage`: `restore_plan=4`, `restore_run=5`, `restore_ack=6`.
  - `AgentMessage`: `restore_planned=6`, `restore_progress=7`, `restore_result=8`, `restores_in_flight=9`.
- **Shared target builder:** `target.FromSpec(spec *agentpb.TargetSpec) (target.Target, error)`, moved verbatim from `cli.targetFromSpec`. The CLI and agent wiring call it.
- **Progress hook:** the `restore.Restorer` field `Progress func(stage, detail string)`, called if non-nil:
  - `verify` before preflight;
  - `safety_backup` before the safety backup;
  - `stop` before stopping;
  - `restore_entry` with the entry path before each entry is written;
  - `start` before restarting.
- **Catalogue export:** `(*catalog.Catalog).TargetSpec(ctx, id string) (*agentpb.TargetSpec, error)` wraps the existing unexported `targetSpec` in its own read transaction. It returns `catalog.ErrNotFound` for an unknown id.

- [ ] **Step 1: Write failing tests.**
  - `TestFromSpec` (table): s3 and sftp specs build targets; an unknown type gives an error containing `type "ftp" is not supported`.
  - `TestRestorerReportsProgress`: with the fake engine and a one-volume plan, `Progress` receives exactly `verify, safety_backup, stop, restore_entry(volumes/app/data), start`, in that order.
  - `TestCatalogTargetSpec`: a stored S3 target round-trips with its secret key; an unknown id gives `ErrNotFound`.
- [ ] **Step 2: Run** `go test ./internal/target/ ./internal/restore/ ./internal/catalog/ -run 'FromSpec|ReportsProgress|CatalogTargetSpec'`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement**, add the proto messages, run `make proto-gen`, and keep `make proto-lint` clean.
- [ ] **Step 4: Run** `make lint test`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(proto): add restore messages and a shared target builder`.

### Task 2: Agent restore handler

**Files:**
- Create:
  - `internal/agent/restore.go`
  - `internal/agent/restore_test.go`
- Modify: `internal/agent/executor.go` — export what the handler reuses. Only rename if needed, keeping the behaviour.

**Interfaces:**
- Consumes Task 1.
- Produces:
  ```go
  type RestoreHandler struct {
      Engine      dockerx.Engine
      ScratchDir  string
      AgentID     string
      HelperImage string
      Targets     func(*agentpb.TargetSpec) (target.Target, error)
      Discover    func(ctx context.Context) ([]discovery.Job, error)
      Policy      func() *agentpb.EffectivePolicy // current cached policy
      Now         func() time.Time
      Log         *slog.Logger
  }
  func (h *RestoreHandler) Plan(ctx context.Context, m *agentpb.RestorePlan) *agentpb.RestorePlanned
  func (h *RestoreHandler) Run(ctx context.Context, m *agentpb.RestoreRun, progress func(stage, detail string)) *agentpb.RestoreResult
  ```
- **Plan:**
  1. Discover, then find `m.Job`. If it is missing, the error is `job <job> not found on this host`.
  2. Get the manifest: `m.Source.ManifestJson`, or else download the archive through `Targets(m.Source.Target)` into the scratch dir (`backup.DownloadPrefix`) and `archive.ReadManifest` it with `age.ParseIdentities(m.Identity)`. Delete the download afterwards.
  3. Run `restore.BuildPlan`, then fill `lines = restore.Describe`, `stop` and `unmapped` (entry paths), and `manifest_json`.
  4. Any error goes into `error`, and the other fields stay empty.
- **Run:**
  1. `progress("download", "")`, then download the archive.
  2. Read and check the manifest: its job must equal `m.Job`.
  3. Run `BuildPlan`.
  4. Take `backup.LockJob`. `ErrJobBusy` gives the error `job <job> is busy; nothing was changed`.
  5. Find the job's policy in `Policy()`. If none applies, the error is `no policy applies to job <job>; the safety backup needs a target`, and nothing has changed.
  6. Build `restore.NewRestorer(Engine, HelperImage, credentialLookup(policy), safety)` with `Progress: progress`.
     - `safety` runs `jobrun.Execute` with `PreRestore: true`, the policy's targets and recipients from `Policy().Recipients`, and `HeldLock`.
     - It records the pre-restore key and manifest for the result.
  7. `Execute`.
  8. The result: `ok`, `error`, `safety_archive_key`, `safety_manifest_json`, and `containers_left_stopped`, which is true when the restorer's error says containers were left stopped (use the existing `leftStopped` sentinel; export one if there is none).
  9. Always delete the download, unlock, and set `started_at`/`finished_at` from `Now`.
- **Identity:** parsed only from `m.Identity` and never logged. A parse error gives the error `the key could not be read`, without echoing the input.

- [ ] **Step 1: Write failing tests** with `dockerxfake`, `targetfake` and a real archive built by the existing test helpers:
  - `TestPlanFromHubManifest`: with no download, the lines equal `restore.Describe`.
  - `TestPlanReadsManifestWithKey`: with an empty manifest plus the identity, the manifest is read and the download is removed.
  - `TestPlanBadKey`: the error is `the key could not be read`, and the identity text is not in the error.
  - `TestPlanUnmapped`: `unmapped` lists the entry, and the lines contain "will skip".
  - `TestPlanNothingMaps`: the error contains `nothing to restore`.
  - `TestRunHappyPath`:
    - progress is `download, verify, safety_backup, stop, restore_entry, start`;
    - `ok`;
    - the safety key has the prefix `<agent>/<job>/pre-restore/`;
    - the scratch dir has no `.age` left.
  - `TestRunBusyJob`: with the lock held, the error is `job app is busy; nothing was changed`, and the fake engine saw no stop.
  - `TestRunNoPolicy`.
  - `TestRunJobMismatch`: the archive's job differs from `m.Job`, so the run fails before any change.
- [ ] **Step 2: Run** `go test ./internal/agent/ -run 'Plan|RunHappy|RunBusy|RunNoPolicy|RunJobMismatch'`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make lint test`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(agent): plan and run restores for the hub`.

### Task 3: Agent session: restore messages, outbox, reconnect

**Files:**
- Create:
  - `internal/agent/restore_outbox.go` (+ test)
- Modify:
  - `internal/agent/session.go`
  - `internal/agent/session_test.go`
  - `internal/cli/agentrun.go`

**Interfaces:**
- Consumes Task 2.
- **Outbox:** `RestoreOutbox{Dir string; Log *slog.Logger}` stores `<data>/restore-outbox/<restore-id>.pb`, written atomically like `Outbox`. Methods: `Put(*agentpb.RestoreResult) error`, `Pending() ([]*agentpb.RestoreResult, error)`, `Get(id string) (*agentpb.RestoreResult, bool, error)`, `Ack(id string) error`.
- **Session fields:** `Restores *RestoreHandler` and `RestoreOutbox *RestoreOutbox`. A `restoring map[string]bool` is guarded by `s.mu`.
- **`OnMessage` cases** (never on the receive goroutine; each spawns `go`):
  - `RestorePlan`: run `Plan`, then send `RestorePlanned` bounded.
  - `RestoreRun`:
    - If the id is already in flight, ignore it.
    - If the outbox has it, re-send the result.
    - Otherwise mark it in flight and run with a progress func that sends `RestoreProgress` (bounded, best effort). Then `RestoreOutbox.Put`, clear the in-flight mark, and send `RestoreResult`.
  - `RestoreAck`: `RestoreOutbox.Ack`.
- **`OnConnect` order:** inventory → run starts in flight → buffered run results → buffered restore results → `RestoresInFlight{ids}`, always sent, even when empty.

- [ ] **Step 1: Write failing tests:**
  - `TestRestoreOutbox`: round-trip, then Ack removes.
  - `TestSessionRunsRestoreOffReceiveGoroutine`: `OnMessage` returns while the handler blocks.
  - `TestRestoreRunIsIdempotent`:
    - a second `RestoreRun` with the same id while running is ignored;
    - after the result, a second one re-sends the stored result, and the handler ran once.
  - `TestSessionReportsRestoresOnConnect`: a buffered result is sent before `RestoresInFlight`, which lists the still-running id.
  - `TestRestoreAckClearsOutbox`.
- [ ] **Step 2: Run** `go test ./internal/agent/ -run 'RestoreOutbox|Restore'`. Expected: FAIL.
- [ ] **Step 3: Implement**, and wire `RestoreHandler` and `RestoreOutbox` in `agentrun.go`:
  - same `Engine`, `ScratchDir`, `AgentID` and `HelperImage` as the executor;
  - `Targets: target.FromSpec`;
  - `Discover` from the scheduler's discovery;
  - `Policy` from the session's cached policy.
- [ ] **Step 4: Run** `make lint test`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(agent): handle restore commands on the hub stream`.

### Task 4: Hub restore store and archive listing

**Files:**
- Create:
  - `internal/store/migrations/00015_restores.sql`
  - `internal/restores/store.go`
  - `internal/restores/archives.go`
  - tests for both
- Modify: `CLAUDE.md` (package map: `restores` — restore records, archive listing, orchestration).

**Interfaces:**
- **Migration `00015_restores.sql`**, table `restores`:
  - `id TEXT PK`
  - `source_agent_id TEXT NOT NULL`
  - `job TEXT NOT NULL`
  - `target_id TEXT NOT NULL`
  - `archive_key TEXT NOT NULL`
  - `target_agent_id TEXT NOT NULL`
  - `selection_json TEXT NOT NULL`
  - `state TEXT NOT NULL`
  - `plan_json TEXT`
  - `manifest_json BLOB`
  - `steps_json TEXT NOT NULL DEFAULT '[]'`
  - `error TEXT NOT NULL DEFAULT ''`
  - `safety_archive_key TEXT NOT NULL DEFAULT ''`
  - `safety_manifest_json BLOB`
  - `left_stopped INTEGER NOT NULL DEFAULT 0`
  - `created_by TEXT NOT NULL`
  - `created_at`, `updated_at`: `INTEGER NOT NULL`
  - `started_at`, `finished_at`: `INTEGER`
  - Index `restores_target_job(target_agent_id, job, created_at DESC)`, plus a Down step.
- **Types:**
  - `restores.State` with the eight constants from Global Constraints.
  - `Selection{All bool; Paths []string; IncludeGlobals bool}`
  - `Plan{Lines, Stop, Unmapped []string}`
  - `Step{Stage, Detail string; At time.Time}`
  - `Restore{ID uuid.UUID; SourceAgentID uuid.UUID; Job, TargetID, ArchiveKey string; TargetAgentID uuid.UUID; Selection Selection; State State; Plan *Plan; ManifestJSON []byte; Steps []Step; Error string; SafetyArchiveKey string; SafetyManifestJSON []byte; LeftStopped bool; CreatedBy string; CreatedAt, UpdatedAt time.Time; StartedAt, FinishedAt *time.Time}`
- **`Store{DB *sql.DB; Now func() time.Time}`:**
  - `Create(ctx, Restore) error`.
  - `Get(ctx, id) (Restore, error)` returns `ErrNotFound`. It applies the 15-min planning expiry on read.
  - `List(ctx, ListFilter{AgentID *uuid.UUID; Job string; Limit int}) ([]Restore, error)`: only states `running`, `finished`, `failed`, `interrupted`; newest first; limit default 20, max 100.
  - `SetPlanned(ctx, agentID uuid.UUID, m *agentpb.RestorePlanned) error`: only from `planning`, only for its target agent; a non-empty `error` gives `plan_failed`.
  - `MarkRunning(ctx, id) error`: a compare-and-set from `planned`; otherwise `ErrState`.
  - `RevertToPlanned(ctx, id) error`.
  - `AddProgress(ctx, agentID, *agentpb.RestoreProgress) error`: appends a step, only while `running`.
  - `Finish(ctx, agentID, *agentpb.RestoreResult) (Finished, error)`, with `Finished{New bool; Restore Restore}`. `New` is true only on the first transition from `running` to `finished`/`failed`.
  - `Interrupt(ctx, agentID uuid.UUID, inFlight []string) ([]Restore, error)`: running or planning restores of that agent that are not in `inFlight` become `interrupted`, with the Review Focus 1 error; it returns them.
  - `Active(ctx, agentID uuid.UUID, job string) (bool, error)`: true for `planning` within its expiry, or `running`.
  - `SafetyManifest(ctx, archiveKey string) ([]byte, bool, error)`.
- **Archive listing:**
  - `Archive{Key, TargetID, TargetName, Name, Kind string /*"backup"|"pre-restore"*/; CreatedAt time.Time; SizeBytes int64; RunID string; HasManifest bool}`
  - `Lister{Catalog interface{ ListTargets(ctx) ([]catalog.Target, error); TargetSpec(ctx, id) (*agentpb.TargetSpec, error) }; Runs interface{ ArchiveRuns(ctx, key runs.JobKey) (map[string]string /*archive name→run id*/, error) }; Store *Store; Targets func(*agentpb.TargetSpec) (target.Target, error); Timeout time.Duration /*30s*/}`
  - `(*Lister).List(ctx, key runs.JobKey) (Listing, error)`, with `Listing{Archives []Archive; TargetErrors []TargetError{TargetID, TargetName, Error string}}`.
    - It lists `<agent-id>/<job>/` on every catalogue target concurrently.
    - It keeps direct children that `archive.ParseName` accepts for the job, plus `pre-restore/` children.
    - Results are sorted newest first, then by target name.
    - `HasManifest` is true when the run history (`runs.ArchiveRuns`, run with stored manifest) or `SafetyManifest` knows it.
  - `runs.Service.ArchiveRuns` (new, in `internal/runs`) maps `archive_name` to the run id for ok/partial runs whose stored result has a non-empty manifest.
  - `restores.ManifestFor(ctx, key runs.JobKey, archiveKey string) ([]byte, error)` returns the run's manifest or the safety manifest; `ErrNoManifest` if neither has one.

- [ ] **Step 1: Write failing tests:**
  - `TestStoreLifecycle` (table): planning→planned, planning→plan_failed, planned→running (and the CAS refusal on a second call), running→finished with `New` once, `AddProgress` order.
  - `TestStoreForeignAgentIgnored`.
  - `TestPlanningExpires`: fake clock at +15 min.
  - `TestInterrupt`: only the listed ids stay; it returns the changed rows.
  - `TestListOnlyStarted`.
  - `TestListerMergesTargets`:
    - two `targetfake` targets, one failing, giving one `TargetError`;
    - a pre-restore archive is kind `pre-restore`;
    - a foreign job's file is skipped;
    - `RunID` and `HasManifest` are filled from history.
  - `TestManifestFor`.
- [ ] **Step 2: Run** `go test ./internal/restores/ ./internal/runs/`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make lint test`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(restores): store restores and list archives from targets`.

### Task 5: Hub orchestration and stream wiring

**Files:**
- Create:
  - `internal/restores/orchestrator.go`
  - `internal/restores/orchestrator_test.go`
- Modify:
  - `internal/hubrpc/stream.go` (Sink interface, dispatch)
  - `internal/hub/sink.go`
  - `internal/hubserver/{services.go,serve.go}`
  - tests

**Interfaces:**
- Consumes Tasks 1 and 4, `hubkey.Identity`, `notify.Service.Emit`, `hubrpc.Registry.Push` and `runs.Service.LastPerJob`.
- Produces:
  ```go
  type Orchestrator struct {
      Store    *Store
      Lister   *Lister
      Catalog  interface{ GetJob(ctx, agentID uuid.UUID, job string) (catalog.Job, error); TargetSpec(ctx, id string) (*agentpb.TargetSpec, error); PolicyApplies(ctx, catalog.Job) (bool, error) }
      Push     func(agentID uuid.UUID, m *agentpb.HubMessage) error
      Online   func(agentID uuid.UUID) bool
      Running  func(ctx context.Context, key runs.JobKey) (bool, error) // last run of the job is running
      HubKey   func(ctx context.Context) (age.Identity, error)          // hubkey.Identity; ErrNotKept when not kept
      Notify   interface{ Emit(ctx context.Context, ev notify.Event, dedupeKey string) error }
      Now      func() time.Time
      Log      *slog.Logger
  }
  type PlanRequest struct { SourceAgentID uuid.UUID; Job, ArchiveKey, TargetID string; TargetAgentID uuid.UUID; Selection Selection; Key string; By string }
  func (o *Orchestrator) Plan(ctx context.Context, r PlanRequest) (Restore, error)
  func (o *Orchestrator) Start(ctx context.Context, id uuid.UUID, key string) (Restore, error)
  func (o *Orchestrator) HubKeyKept(ctx context.Context) bool
  // stream side, called by hub.Sink:
  func (o *Orchestrator) Planned(ctx, agentID uuid.UUID, m *agentpb.RestorePlanned) error
  func (o *Orchestrator) Progress(ctx, agentID uuid.UUID, m *agentpb.RestoreProgress) error
  func (o *Orchestrator) Result(ctx, agentID uuid.UUID, m *agentpb.RestoreResult) error
  func (o *Orchestrator) InFlight(ctx, agentID uuid.UUID, m *agentpb.RestoresInFlight) error
  ```
- **Sentinel errors** (the API maps them):
  - `ErrAgentOffline` (409 "agent offline")
  - `ErrBusy` (409 "a restore of this job is already active")
  - `ErrJobRunning` (409 "the job is running")
  - `ErrNoPolicy` (409 "no policy applies to the job")
  - `ErrNotReady` (409 "the restore is not ready to start")
  - `ErrKeyRequired` (422 on `key`: "the hub does not keep its private key; upload the key file")
  - `ErrBadKey` (422 on `key`: "the key could not be read")
  - `ErrNotFound`
- **Plan:**
  - Check that the target agent exists, is not revoked, and has `Job` present; else 422 on `target_agent`.
  - It must be online and not `Active`.
  - Load the target spec. Try `ManifestFor`; with no manifest, an identity is required: the key from the request, else the hub key, else `ErrKeyRequired`.
  - Create a `planning` row and push `RestorePlan`.
  - On `ErrAgentOffline`, set the row to `plan_failed` "agent offline" and return `ErrAgentOffline`.
- **Start:**
  - The row must be `planned`; `confirm` is checked in the API.
  - The target agent must be online.
  - Neither `Active` (another restore) nor `Running` may hold.
  - The policy must apply.
  - Resolve the identity (request key, else hub key, else `ErrKeyRequired`), `MarkRunning`, push `RestoreRun`.
  - On `ErrAgentOffline`, `RevertToPlanned`.
  - On `ErrPushTimeout`, keep `running` (the agent's in-flight report resolves it).
  - Identity serialisation: an uploaded key is passed as the trimmed text the admin gave; the hub key as `(*age.X25519Identity).String()`.
- **Result:**
  - `Finish`; push `RestoreAck` whenever the row is now final, so duplicates are acked too.
  - On `New`, emit `restore_finished` or `restore_failed` with `Event{Kind, At: Now, AgentID: target agent, Job, RunID: restore id, Error}` and dedupe `restore:<id>`.
  - `InFlight` → `Interrupt`, and emit `restore_failed` for each returned row.
  - Emit errors are logged, never returned.
- **`PolicyApplies`:** move the existing `policyApplies` logic from `internal/api/jobs.go` into `catalog`, so the API and the orchestrator share one rule.
- **Wiring:**
  - `hubrpc.Sink` gains `RestorePlanned`, `RestoreProgress`, `RestoreResult`, `RestoresInFlight` (same arguments as above), dispatched in `streamHandler.dispatch`.
  - `hub.Sink` forwards them to an `Restores` field.
  - `hubserver` builds `Store`, `Lister{Targets: target.FromSpec, Timeout: 30 * time.Second}` and `Orchestrator`, and passes it to the sink and to `api.Deps.Restores`.

- [ ] **Step 1: Write failing tests** with an in-memory store, fake push, fake catalogue and the notify fake:
  - `TestPlanPushesRestorePlan`: the manifest from history is in the message, and the identity is empty.
  - `TestPlanNeedsKeyWhenManifestUnknown`:
    - hub key not kept and no request key gives `ErrKeyRequired`;
    - with a key, the message carries it;
    - the hub key is used when kept.
  - `TestIdentityNeverStored`: after Plan and Start with an uploaded key, no column of the `restores` row and no captured log line contains the key text.
  - `TestStartChecks` (table): offline, busy, running, no policy, not planned.
  - `TestStartOfflineReverts`.
  - `TestResultEmitsOnce`: a duplicate result is acked again but emitted once.
  - `TestInFlightAfterResults`: a buffered result delivered before `RestoresInFlight` keeps `finished`; an unlisted running restore becomes `interrupted` and emits `restore_failed`.
  - `TestStreamDispatchesRestoreMessages` in `hubrpc`.
- [ ] **Step 2: Run** `go test ./internal/restores/ ./internal/hubrpc/ ./internal/hub/`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make lint test`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(restores): orchestrate restores over the agent stream`.

### Task 6: Restore API and audit

**Files:**
- Create:
  - `internal/api/restores.go`
  - `internal/api/restores_test.go`
- Modify:
  - `internal/api/api.go` (Deps, `registerRoutes`)
  - `web/src/api/schema.d.ts` (`make api-gen`)

**Interfaces:**
- Consumes Task 5 through `api.Restores`, an interface with `Plan`, `Start`, `HubKeyKept`, `Get`, `List` and `ListArchives`. A small adapter in `hubserver` satisfies it by combining `Orchestrator`, `Store` and `Lister`.
- **Routes:**
  - `GET /jobs/{agent}/{job}/archives` (viewer), `list-archives`, returns:
    - `archives: [{key, target_id, target_name, name, kind (backup|pre-restore), created_at, size_bytes, run_id|null, has_manifest}]`
    - `target_errors: [{target_id, target_name, error}]`
    - `hub_key_kept: bool`
  - `POST /restores` (admin, 202), `plan-restore`. Body: `{source_agent uuid, job, archive_key, target_id, target_agent uuid, selection {all, paths[], include_globals}, key? (write-only)}`. Returns `{id}`.
    - 422 when `selection` has both or neither of all/paths.
  - `GET /restores/{id}` (viewer), `get-restore`, returns `restoreView`:
    - `{id, state, source_agent_id, job, archive_key, target_id, target_agent_id, selection, plan {lines, stop, unmapped}|null}`
    - `entries: [{kind, service, name, path, size}]`, parsed from the manifest, empty if none
    - `steps: [{stage, detail, at}]`
    - `error, safety_archive_key, left_stopped, created_by, created_at, started_at|null, finished_at|null, hub_key_kept`
  - `POST /restores/{id}/start` (admin, 202), `start-restore`. Body `{confirm, key?}`; 422 on `confirm` when it isn't the job name: "type the job name to confirm".
  - `GET /restores?agent=&job=&limit=` (viewer), `list-restores`, returns `{restores: [restoreView without entries]}`.
- **Audit:** `restore.start` with object `<target-agent-id>/<job>` and detail `{restore_id, archive_key, source_agent_id, selection: "all" | <n> entries}`. Never the key.
- **Error mapping:** the Task 5 sentinels map to the statuses and detail strings given there.

- [ ] **Step 1: Write failing tests** (table, through the router with a fake `Restores`):
  - role gating: a viewer gets 403 on both POSTs and 200 on the GETs;
  - the confirm mismatch gives 422;
  - each sentinel gets its status and detail;
  - the archives response shape;
  - `TestRestoreKeyNeverEchoed`: a 422 for a bad key, the audit row and the restore view contain no key text;
  - the audit row for `restore.start`.
- [ ] **Step 2: Run** `go test ./internal/api/ -run Restore`. Expected: FAIL.
- [ ] **Step 3: Implement**, then `make api-gen`.
- [ ] **Step 4: Run** `make lint test web-lint web-test`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(api): plan, start and list restores`.

### Task 7: Web: archives, restore history, restore page

**Files:**
- Create:
  - `web/src/features/restores/ArchivesCard.tsx`
  - `RestoresCard.tsx`
  - `RestorePage.tsx`
  - `restoreState.ts`
  - tests
- Modify:
  - `web/src/features/jobs/JobPage.tsx`
  - `web/src/router.tsx`
  - `web/src/api/queries.ts`
  - `web/src/ui/status.tsx`
  - `web/src/i18n/{en,de}/*`, with a new `restores.ts` in both

**Interfaces:**
- **Queries:** `archivesQuery(agent, job)` with key `['archives', agent, job]`; `restoreQuery(id)` with key `['restore', id]`; `restoresQuery(agent, job)` with key `['restores', agent, job]`.
- **Job page:**
  - **Archives card:** created, kind badge (pre-restore marked), target, size.
    - For admins, a "Restore" link to `/jobs/$agent/$job/restore?archive=<key>&target=<target_id>` (Task 8 builds the route).
    - Target errors show as a warning line per target.
  - **Restores card:** started, target host, state badge, created by, a link to `/restores/$id`.
- **Restore page** (`/restores/$id`, any signed-in user):
  - The state badge: `finished` ok, `running`/`planning` warning-neutral, `failed`/`plan_failed`/`interrupted` failed.
  - The steps with localised stage names.
  - The error and a prominent left-stopped warning.
  - The safety backup key with an admin "Restore this backup" link (the same wizard link, `kind=pre-restore`).
  - Polling every 2 s while `planning`/`running`.

- [ ] **Step 1: Write failing tests:**
  - ArchivesCard: rows, the target-error warning, the Restore link for admin only.
  - RestoresCard: rows and links.
  - RestorePage:
    - steps in en and de;
    - the 2 s refetch while running, which stops when finished;
    - the left-stopped warning;
    - the safety link for admin only.
  - `restoreState` maps the eight states to the four colours.
- [ ] **Step 2: Run** `npm --prefix web test`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make web-lint web-test build`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): show archives, restore history and restore progress`.

### Task 8: Web: restore wizard

**Files:**
- Create:
  - `web/src/features/restores/RestoreWizard.tsx`
  - step components: `ArchiveStep.tsx`, `SelectionStep.tsx`, `TargetStep.tsx`, `ConfirmStep.tsx`
  - `wizardModel.ts`
  - tests
- Modify:
  - `web/src/router.tsx` (admin route `/jobs/$agent/$job/restore`, search params `archive`, `target`)
  - i18n

**Interfaces:**
- Consumes Task 6's API and Task 7's queries.
- **The four steps:**
  1. **Archive:** the chosen archive's name, target, size and kind. With `has_manifest`, it shows the entries (from the run's `result.manifest`, or after planning). Without it, it says "the target host will read the contents" and, when `!hub_key_kept`, shows a key-file field (`SecretField`, multiline, held in component state only).
  2. **Selection:** "Everything", or a checkbox list grouped by service, kind and size. "Include database roles" is shown only if a `db-globals` entry exists. Without a manifest, only "Everything".
  3. **Target host:** hosts whose job with this name is present.
     - The default is the source host if eligible.
     - Offline or revoked hosts are disabled, with the reason.
     - The source host of a revoked agent is never a target.
  4. **Confirm:**
     - `POST /restores`, then poll until it is not `planning`.
     - Show the plan lines, the stop list and unmapped as "will be skipped".
     - `plan_failed` shows the error and a Back button.
     - Then a "Type the job name" field, the key field if needed again, and Start, which calls `POST /restores/{id}/start` and navigates to `/restores/$id`.
- The key is never put in the query cache, the URL or a mutation variable that outlives the request. Use `gcTime: 0` on both mutations and scrub as on the Targets page.

- [ ] **Step 1: Write failing tests** with a mocked API:
  - the step flow end to end;
  - the selection body (`all` vs `paths`, `include_globals`);
  - the target list filtering (offline/revoked disabled);
  - plan polling until planned, then the lines shown;
  - `plan_failed` shows the error;
  - a confirm mismatch is blocked client-side;
  - the key field only when `!hub_key_kept` and the manifest is unknown, or on a 422 `key` error;
  - the 409 detail strings shown as toasts;
  - a `secretPlaces`-style test that the key text appears in no query/mutation cache entry after start.
- [ ] **Step 2: Run** `npm --prefix web test`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make web-lint web-test build`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): add the restore wizard`.

### Task 9: End-to-end, docs, follow-ups

**Files:**
- Create: `e2e/restore_test.go` (`//go:build e2e`).
- Modify:
  - `docs/development.md`
  - `docs/plans/2026-12-08-hortix-plan-2-followups.md` (append "From Plan 5")
  - `docs/specs/2026-12-08-hortix-design.md` (§7: a note on the builder calls above, and the decision log rows)

**Interfaces:** consumes everything above.

- [ ] **Step 1: Write the failing e2e** `TestHubAgentRestoreRoundTrip`:
  1. Start hub, agent, MinIO and an app container with a labelled volume holding `v1`.
  2. Run now; wait for an ok run.
  3. Write `v2` into the volume.
  4. Through the API as admin:
     - list archives, which includes the run's archive with `has_manifest`;
     - `POST /restores` with selection all and target the same host;
     - poll until `planned`, and assert the lines contain "will replace contents";
     - start with `confirm` = job name;
     - poll until `finished`.
  5. Assert:
     - the volume holds `v1` again;
     - the app container is running;
     - a `pre-restore/` archive exists in the bucket;
     - the safety archive is listed with kind `pre-restore` and `has_manifest`;
     - an audit row `restore.start` exists;
     - no run row's `started_at` lies inside the restore's run window except as `skipped_busy`.
- [ ] **Step 2: Run** it. Expected: FAIL before the full wiring, PASS after.
- [ ] **Step 3: Docs.**
  - `development.md`: the restore flow, states, key handling (uploaded key in memory only), the safety backup (whole job, 7 days, cleaned by the job's next run), and the interrupted state.
  - Known limitations:
    - same job name only (CLI `--from-job` for renames);
    - no cancel;
    - a pre-restore archive of a job that never runs again is not cleaned up;
    - archives unknown to the hub need the key to plan.
  - Follow-ups "From Plan 5": deferred minors from the ledger, plus "manifest sidecar file to avoid full downloads for planning".
- [ ] **Step 4: Run** `make lint test test-integration web-lint web-test build web-e2e image test-e2e` (with `DOCKER_HOST` set on this Mac). Expected: PASS.
- [ ] **Step 5: Commit** `test(e2e): restore through the hub` and `docs: document restore from the UI`.
