# Hortix Plan 4 — Operations Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make Hortix operable without watching the UI. It adds:
- a second target type, an SSH server reached over SFTP;
- notifications by e-mail and webhook, routed per policy;
- hub-side detection of missed runs and offline agents;
- a Prometheus `/metrics` endpoint and a JSON health endpoint;
- the web UI for all of this.

**Architecture:**
- **SFTP target.** `internal/target` gets an SFTP implementation of the existing `Target` interface. The agent dials the SSH server directly; the hub only stores and pushes the settings, the same way as for S3.
- **Notifications are hub-side.**
  - Channels (e-mail or webhook) are catalogue items like targets: in the config file or the UI, managed items read-only, secrets sealed.
  - A policy lists the channels for its jobs' events. Agent events go to every channel that subscribes to them.
  - Events are written to a SQLite outbox. A dispatcher loop sends them with retries, so a down mail server never blocks run ingestion or loses an alert across a hub restart.
- **One monitor loop on the hub** ticks every minute and does two things:
  - It marks scheduled runs that never arrived as `missed`, by writing a hub-made run row.
  - It detects agents that have been offline for more than 5 minutes, and their return.
- **Metrics** come from a custom Prometheus registry that reads the store at scrape time. `/metrics` and `/health` are plain HTTP handlers protected by a bearer token. They are off until a token is configured.

**Tech Stack:**
- Go 1.27, plus:
  - `github.com/pkg/sftp`, with the existing `golang.org/x/crypto/ssh`;
  - `github.com/prometheus/client_golang`, using its own registry and never the global default registry.
- E-mail through stdlib `net/smtp`.
- Web: the existing SPA stack from Plan 3, with no new npm dependency.
- Nothing else without a line in the task report saying why.

**Spec:** `docs/specs/2026-12-08-hortix-design.md`. This plan covers:
- §5.2: the second target type, and notifications (SMTP e-mail and generic JSON webhook) with their events;
- §5.4: `notifications` in the config file, and policy routing;
- §8: the Notifications page, missed and failing jobs on top of the overview;
- §9 Monitoring, in full;
- §13 milestone 4. Retention is already done; it shipped in Plans 1 and 2.

**Deviation from the spec, decided by Claude when the owner chose to dive in:**
- The spec names "rsync over SSH". This plan builds an **SFTP** target instead (config `type: sftp`), and Task 1 updates the spec and its decision log.
- Why:
  - Hortix archives are whole, encrypted, compressed files, so rsync's delta transfer brings nothing.
  - SFTP keeps the single static binary (no `rsync`/`ssh` in the image).
  - The remote host only needs SSH with the SFTP subsystem, which every NAS and Linux server has.
- The settings are the spec's: host, port, user, SSH private key, known-host fingerprint, remote path.

**Plan series:**
- Plans 1–3 (done): agent core, hub core, web UI.
- **Plan 4 (this): operations.**
- Plan 5: restore from the UI. It emits the `restore_finished`/`restore_failed` events this plan defines.
- Plan 6: docs, website, v1.0.

## Global Constraints

- **Conventions:** Plan 3's Global Constraints still apply:
  - commits;
  - `CGO_ENABLED=0`;
  - `/api/v1` routing and the committed `schema.d.ts` (run `make api-gen` after an API shape change, `make proto-gen` after a proto change);
  - en/de catalogues with key parity;
  - status colours, roles, managed resources, write-only secrets, error display;
  - polling every 15 s on the overview, host and job pages;
  - about 400 lines per file as the split signal, no `init()`, no package-level mutable state.
- **Clock:** every new service takes `Now func() time.Time`, wired from `hubserver.Deps.Now`. Loops take their tick interval as a field so tests can drive them with a fake clock and a manual tick, never with `time.Sleep`.
- **Migrations** are additive, numbered from `00010`.
- **Secrets:** the SSH private key, the SMTP password, the webhook signing secret and the metrics token:
  - come from `${VAR}` or `*_file` in the config (add `private_key`, `signing_secret` and `metrics_token` to `secretFields` in `internal/config/load.go`; `password` is already covered);
  - are sealed with secretbox, with AAD `target:<id>:private_key`, `channel:<id>:password` and `channel:<id>:signing_secret`;
  - are write-only in the API, which reports `*_set` booleans instead;
  - never appear in logs, error messages, audit details, notification payloads or metrics.
- **Fixed timings** (constants in code; only the grace is configurable):

  | Setting | Value |
  |---|---|
  | Missed-run grace | `hub.missed_grace` (duration), default `30m`, minimum `5m` |
  | Early-start tolerance | 5 min |
  | Monitor tick | 1 min |
  | Agent offline | after 5 min without a connection |
  | Missed-run online gate | the agent connected for at least 2 min |
  | Failure reminder | 24 h |
  | Send timeout | 30 s |
  | Retry delays | 1 m, 5 m, 15 m, 1 h, 6 h; the 6th failed attempt marks the delivery `failed` |
- **Event kinds** (exact strings): `run_failed`, `run_missed`, `run_recovered`, `agent_offline`, `agent_online`, `restore_finished`, `restore_failed`, plus `test` for the send-test button. Plan 4 emits all but the two restore kinds.
- **Notification texts** exist in English and German. The channel's `language` (`en`|`de`, default `en`) picks one.
- **Not in this plan:**
  - per-job notification overrides (routing is per policy);
  - chat-specific formats (Slack, ntfy and others take the generic webhook);
  - hub-side probing of SFTP host keys;
  - `rsync` daemon targets.

## Review Focus

1. **The hub restarts, or an agent reconnects after an outage.**
   - No false `run_missed` or `agent_offline` alerts: offline time counts from the later of the agent's last heartbeat and the hub start.
   - Missed runs are only judged for agents connected for at least 2 minutes, so their outbox has flushed.
   - After a long gap only the newest overdue slot per job is judged.
   - Tested in Task 6: `TestMonitorNoFalseAlarmsAfterHubRestart` and `TestMonitorJudgesOnlyNewestSlot`.
2. **A notification channel is broken** (wrong SMTP password, webhook returns 500, DNS fails).
   - Run ingestion and the API are not slowed or failed by it.
   - Delivery retries on the fixed schedule and is never sent twice after a hub restart.
   - The channel shows the last error in the UI, and the error text carries no secret.
   - Tested in Task 4: `TestDispatcherRetriesAndGivesUp`, `TestDispatcherSurvivesRestart`, `TestSendErrorsCarryNoSecret`.
3. **The SFTP server's host key does not match the configured fingerprint** (server reinstalled, or a man in the middle).
   - Nothing is uploaded, listed or deleted.
   - The run fails with an error naming the expected and the received fingerprint.
   - There is never a trust-on-first-use fallback.
   - Tested in Task 1: `TestSFTPHostKeyMismatch` (integration).
4. **An SFTP upload is cut mid-transfer.** No file is left under the archive's final name, and List never returns a partial upload, so retention never counts it. Tested in Task 1: `TestSFTPInterruptedPutLeavesNoArchive`.
5. **A job keeps failing, every hour for days.**
   - The admin gets one `run_failed` when it starts failing, a reminder at most every 24 h, and one `run_recovered` when it works again. They don't get 24 mails a day.
   - The same holds for repeated `run_missed`.
   - Tested in Task 5: `TestFailureAlertsAreDeduplicated`.

---

### Task 1: SFTP target

**Files:**
- Create: `internal/target/sftp.go`, `internal/target/sftp_test.go`, `internal/target/sftp_integration_test.go` (`//go:build integration`).
- Modify:
  - `go.mod`/`go.sum`: add `github.com/pkg/sftp`;
  - `docs/specs/2026-12-08-hortix-design.md`: §2, §4 diagram label, §5.2, §5.4 and the §16 decision log row "Second target type: SFTP instead of rsync" by Claude, with the reason from this plan's header.

**Interfaces:**
- Produces:
  - `type SFTPConfig struct { Name, Host string; Port int; User, Path, PrivateKey, HostKey string; Timeout time.Duration }`.
  - `func NewSFTP(cfg SFTPConfig) (Target, error)`:
    - parses the OpenSSH private key and checks that `HostKey` has the form `SHA256:<43 base64 chars>`;
    - does no network I/O;
    - port 0 means 22, and a timeout of 0 means 30 s;
    - refuses passphrase-protected keys with "encrypted private keys are not supported";
    - its errors never contain key material.
  - `func HostKeyFingerprint(pub ssh.PublicKey) string` returns `ssh.FingerprintSHA256`. Tests and docs use it.
- Behaviour:
  - Every operation dials, verifies the host key with a `HostKeyCallback` comparing `ssh.FingerprintSHA256(key)` with `HostKey`, and closes. On a mismatch the error is `host key mismatch: got SHA256:…, want SHA256:…`.
  - Keys map to `<Path>/<key>`. A key with an empty, `.` or `..` segment, or a leading `/`, is an error.
  - **Put:** `MkdirAll` the parent, write `<final>.partial`, then `PosixRename` over the final name (fall back to `Rename` after removing the target). If anything fails, remove the `.partial` file.
  - **List:** a recursive walk with the prefix rule from `target.go`. Files ending in `.partial` are skipped, and the result is sorted by key.
  - **Get:** a missing file returns an error wrapping `ErrNotFound`.
  - **Delete:** a missing file is not an error.

- [ ] **Step 1: Write failing unit tests**, in `TestNewSFTP`, a table:
  - a valid ed25519 key with a valid fingerprint is ok;
  - port 0 becomes 22;
  - a bad fingerprint (`MD5:…`, or `SHA256:` with the wrong length) is an error;
  - an encrypted key is an error whose text does not contain the key;
  - a key `a/../b` is refused.
- [ ] **Step 2: Write failing integration tests** against an SFTP server container started with testcontainers-go:
  - Use `atmoz/sftp` or `linuxserver/openssh-server` with a pinned tag. The client key comes from `ssh.MarshalAuthorizedKey` of a key made in the test.
  - Read the server's fingerprint with `ssh-keygen -lf` via exec, or with a first dial that records the key.
  - The tests:
    - `TestSFTP`: the Put/List/Get/Delete round trip mirrors `TestS3`, including the prefix rule (`a1/shop` vs `a1/shopping`).
    - `TestSFTPHostKeyMismatch`: a wrong fingerprint means Put fails with the mismatch text and List afterwards with the right fingerprint is empty.
    - `TestSFTPInterruptedPutLeavesNoArchive`: a reader that errors after 1 MiB means Put returns the error, no final-name file exists, and List returns nothing.
- [ ] **Step 3: Run them.** `go test ./internal/target/...` and `go test -tags integration -run SFTP ./internal/target/...`. Expected: FAIL (undefined).
- [ ] **Step 4: Implement** `sftp.go` and update the spec.
- [ ] **Step 5: Run** `make lint test` and `DOCKER_HOST=… make test-integration` (on this Mac the socket is `~/.docker/run/docker.sock`). Expected: PASS.
- [ ] **Step 6: Commit**: `feat(target): add the SFTP target`.

### Task 2: SFTP targets in config, catalog, API and agent

**Files:**
- Create: `internal/store/migrations/00010_sftp_targets.sql`.
- Modify:
  - `internal/config/{config.go,validate.go,load.go}` and tests;
  - `proto/hortix/agent/v1/agent.proto` (regenerate);
  - `internal/catalog/{targets.go,reconcile.go,effective.go}` and tests;
  - `internal/agent/standalone.go`, `internal/cli/agentrun.go` (`targetFromSpec`);
  - `internal/api/targets.go` and tests;
  - `web/src/api/schema.d.ts` (regenerated);
  - `internal/cli/configcmd_test.go`, `internal/config/config_test.go`: replace the "rsync is not supported yet" expectations.

**Interfaces:**
- Consumes: Task 1 `target.NewSFTP`, `SFTPConfig`.
- Produces:
  - Config:
    - `config.Target.SFTP *SFTP`, with `type SFTP struct { Host string \`yaml:"host"\`; Port int \`yaml:"port"\`; User string \`yaml:"user"\`; Path string \`yaml:"path"\`; PrivateKey string \`yaml:"private_key"\`; HostKey string \`yaml:"host_key"\` }`.
    - Validation for `type: sftp`: `host`, `user`, `path`, `private_key` and `host_key` are required; `host_key` matches `^SHA256:[A-Za-z0-9+/]{43}$`; `port` is 0 or 1–65535.
    - `type: rsync` now reports `unknown type "rsync" (use sftp)`.
  - Migration `00010`: on `targets`, add `sftp_host`, `sftp_user`, `sftp_path` and `sftp_host_key` as `TEXT NOT NULL DEFAULT ''`, `sftp_port INTEGER NOT NULL DEFAULT 0`, and `private_key_sealed BLOB NOT NULL DEFAULT x''`.
    - S3 rows keep empty SFTP columns, and SFTP rows store empty `access_key_sealed`/`secret_key_sealed` blobs.
  - Catalog:
    - `catalog.Target.SFTP SFTPSettings` and `HasPrivateKey bool`, with `type SFTPSettings struct { Host string; Port int; User, Path, HostKey string; PrivateKey string /* write-only; empty on update keeps the stored key */ }`.
    - The type of an existing target cannot change; that is a 422 `type cannot change`.
  - Proto: `TargetSpec.sftp = 5` (`SFTPSpec { string host = 1; int32 port = 2; string user = 3; string path = 4; string private_key = 5; string host_key = 6; }`).
  - API:
    - `targetBody.SFTP` has `host, port, user, path, host_key, private_key` (`private_key` is write-only).
    - `targetView.SFTP` has `host, port, user, path, host_key, private_key_set`.
    - The view shows only the block that matches `type`; the other one is `null`. Use the Plan 3 nullable-alias pattern.
  - The agent's `targetFromSpec` and the standalone builder switch on `type`: `s3`, `sftp`, else the existing error.

- [ ] **Step 1: Write failing tests.**
  - `TestValidateSFTPTarget` (table): each required field missing; a bad fingerprint; port 70000; a literal `private_key` is refused as a secret.
  - `TestCatalogSFTPTargetRoundTrip`: create, get (`HasPrivateKey` true, key not returned), update with an empty key keeps it, a type change is refused.
  - `TestReconcileSFTPTarget`: a managed SFTP target from the file; changing the key file content reseals it.
  - `TestEffectiveCarriesSFTP`.
  - `TestTargetFromSpecSFTP` (cli).
  - `TestStandaloneSFTPTarget` (agent).
  - `TestTargetAPISFTP`: create returns 201; the view has `sftp.private_key_set=true` and `s3=null`; it never contains the key.
  - Make the `policyrev` fixtures change only where expected.
- [ ] **Step 2: Run** `go test ./internal/config/... ./internal/catalog/... ./internal/api/... ./internal/agent/... ./internal/cli/...`. Expected: FAIL.
- [ ] **Step 3: Implement**, then run `make proto-gen api-gen`.
- [ ] **Step 4: Run** `make proto-lint lint test`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat: configure SFTP targets in the file, the catalog and the API`.

### Task 3: Notification channels and policy routing

**Files:**
- Create:
  - `internal/store/migrations/00011_notifications.sql`;
  - `internal/catalog/{channels.go,channels_test.go}`;
  - `internal/api/{channels.go,channels_test.go}`.
- Modify:
  - `internal/config/{config.go,validate.go,load.go}` and tests;
  - `internal/catalog/{policies.go,reconcile.go}` and tests;
  - `internal/api/{api.go,policies.go}`;
  - `web/src/api/schema.d.ts`.

**Interfaces:**
- Produces:
  - **Config** (top level):
    - `File.Notifications []Channel`, with `type Channel struct { ID, Name, Type string; Language string \`yaml:"language"\`; Events []string \`yaml:"events"\`; Email *Email \`yaml:"email"\`; Webhook *Webhook \`yaml:"webhook"\` }`.
    - `type Email struct { Host string; Port int; Security string /* starttls|tls|none */; Username, Password, From string; To []string }`.
    - `type Webhook struct { URL string; SigningSecret string \`yaml:"signing_secret"\` }`.
    - `Policy.Notifications []string` holds channel ids.
    - Validation:
      - the type is `email` or `webhook`;
      - `language` is empty, `en` or `de`;
      - events are a subset of the Global Constraints kinds without `test`, and empty means all;
      - email needs `host`, `from` and at least one `to`, with `security` defaulting to `starttls`;
      - `username` without `password` is an error;
      - the webhook needs an `http`/`https` `url`;
      - policy channel ids must exist.
    - Replace the `notifications: {}` unknown-key test with a valid-section test.
  - **Migration `00011`:**
    - `notification_channels(id TEXT PK, name TEXT NOT NULL UNIQUE, type TEXT NOT NULL, language TEXT NOT NULL DEFAULT 'en', events TEXT NOT NULL DEFAULT '' /* comma list, '' = all */, email_host, email_security, email_username, email_from, email_to /* comma list */, webhook_url TEXT NOT NULL DEFAULT '', email_port INTEGER NOT NULL DEFAULT 0, password_sealed BLOB NOT NULL DEFAULT x'', signing_secret_sealed BLOB NOT NULL DEFAULT x'', managed INTEGER NOT NULL DEFAULT 0, config_removed INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL)`.
    - `policy_channels(policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE, channel_id TEXT NOT NULL REFERENCES notification_channels(id) ON DELETE RESTRICT, PRIMARY KEY(policy_id, channel_id))`.
  - **Catalog:**
    - `catalog.Channel{ID, Name, Type, Language string; Events []string; Email EmailSettings; Webhook WebhookSettings; Managed, ConfigRemoved, HasPassword, HasSigningSecret bool; CreatedAt, UpdatedAt time.Time}`.
    - Methods `ListChannels`, `GetChannel`, `CreateChannel`, `UpdateChannel`, `DeleteChannel` (returns `ErrInUse` with policy refs), `DuplicateChannel`, with the same managed/in-use rules as targets.
    - `catalog.Policy.ChannelIDs []string`.
    - `func (c *Catalog) ChannelSecrets(ctx, id string) (password, signingSecret string, err error)` is for the dispatcher only.
    - Reconcile handles `notifications` like targets: create, update, flag removed, delete unused.
  - **API:**
    - Routes: `list-channels` and `get-channel` (viewer), `create-channel`, `update-channel`, `delete-channel` and `duplicate-channel` (admin), under `/notifications`.
    - The view gets `used_by` and the `*_set` flags. Admin mutations write the audit actions `channel.create`, `channel.update`, `channel.delete` and `channel.duplicate`. They do not push to agents.
    - The policy view and body gain `channel_ids`.

- [ ] **Step 1: Write failing tests.**
  - `TestValidateChannels` (table): each rule above.
  - `TestCatalogChannelCRUD`: secrets are sealed and never returned; an empty password on update keeps it.
  - `TestChannelInUse`: deleting a channel used by a policy returns `ErrInUse` with refs.
  - `TestReconcileChannels`: managed, the file edit changes it, removal while in use is flagged.
  - `TestPolicyChannelIDs`.
  - `TestChannelAPI`: viewer GET 200 and viewer POST 403; managed PUT returns 409 with the file path; the view never contains secrets.
- [ ] **Step 2: Run** the package tests. Expected: FAIL.
- [ ] **Step 3: Implement**, then run `make api-gen`.
- [ ] **Step 4: Run** `make lint test`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat: add notification channels and route them per policy`.

### Task 4: Notification engine: events, outbox, senders, dispatcher

**Files:**
- Create:
  - `internal/notify/{event.go,route.go,outbox.go,render.go,email.go,webhook.go,dispatch.go}` and tests;
  - `internal/store/migrations/00012_notify_outbox.sql`.
- Modify:
  - `internal/api/channels.go`: add the test route and the delivery status;
  - `internal/hubserver/{services.go,serve.go}`: wire the service and the dispatcher loop;
  - `CLAUDE.md`: add `notify` to the package map.

**Interfaces:**
- Consumes: Task 3 `catalog.Channel`, `ChannelSecrets`, `Policy.ChannelIDs`, `Job.EffectivePolicy`.
- Produces:
  - `type Kind string`, with constants for the Global Constraints kinds.
  - `type Event struct { Kind Kind; At time.Time; AgentID uuid.UUID; AgentName, Job string; RunID string; Status string; Error string; ExpectedAt *time.Time; Since *time.Time }`.
  - `notify.Service{DB *sql.DB; Catalog *catalog.Catalog; Now func() time.Time; Log *slog.Logger; PublicURL string}`.
    - `func (s *Service) Emit(ctx, ev Event, dedupeKey string) error` resolves the channels:
      - job kinds go to the job's effective-policy channels;
      - agent kinds go to all channels;
      - both are filtered by each channel's `events`.
      - It writes one outbox row per channel. `UNIQUE(dedupe_key, channel_id)` makes a repeat a no-op.
  - `type Sender interface { Send(ctx, ch catalog.Channel, secrets Secrets, msg Message) error }`, with `EmailSender{Dial …}` and `WebhookSender{Client *http.Client}`.
  - `notify.Dispatcher{Service; Senders map[string]Sender; Tick time.Duration}`.
    - `Run(ctx)`: every tick (10 s) it sends the due rows (oldest first, at most 50) and records `attempts`, `next_attempt_at`, `status` (`pending|sent|failed`), `last_error` and `sent_at`.
  - `func (s *Service) SendTest(ctx, channelID string) error` sends a `test` event synchronously, bypassing the outbox.
  - `func (s *Service) LastDelivery(ctx, channelID string) (*Delivery, error)` returns the newest sent or failed row.
  - Migration `00012`: `notify_outbox(id TEXT PK, channel_id TEXT NOT NULL REFERENCES notification_channels(id) ON DELETE CASCADE, dedupe_key TEXT NOT NULL, event_json TEXT NOT NULL, status TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, next_attempt_at INTEGER NOT NULL, last_error TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, sent_at INTEGER NULL, UNIQUE(dedupe_key, channel_id))`, plus an index on `(status, next_attempt_at)`.
  - **Rendering** (`render.go`): `func Render(ev Event, lang string, publicURL string) Message` returns `Message{Subject, Text string; JSON []byte}`.
    - The subject is `[Hortix] <title>: <agent>/<job>`, or `[Hortix] <title>: <agent>` for agent kinds.
    - Titles:

      | Kind | en | de |
      |---|---|---|
      | `run_failed` | Backup failed | Backup fehlgeschlagen |
      | `run_missed` | Backup missed | Backup ausgeblieben |
      | `run_recovered` | Backup OK again | Backup wieder OK |
      | `agent_offline` | Host offline | Host offline |
      | `agent_online` | Host back online | Host wieder online |
      | `restore_finished` | Restore finished | Wiederherstellung abgeschlossen |
      | `restore_failed` | Restore failed | Wiederherstellung fehlgeschlagen |
      | `test` | Test notification | Testbenachrichtigung |

    - The text body has the times in UTC (RFC 3339), the run status and error, and a link `<public_url>/jobs/<agent-id>/<job>` (agent kinds: `/agents/<agent-id>`) when `PublicURL` is set.
    - The webhook JSON is exactly `{"event","at","agent":{"id","name"},"job","run":{"id","status","error"}|null,"expected_at"|null,"since"|null,"message","url"|null}`, where `message` is the text's first line.
  - **E-mail:**
    - `security`: `tls` means implicit TLS (default port 465), `starttls` requires STARTTLS (587), `none` is plain (25).
    - `PLAIN` auth is used only when a username is set, and never over `none` unless the host is loopback.
    - Use `Date`, `Message-ID` and `Content-Type: text/plain; charset=utf-8` headers, with an RFC 2047-encoded subject.
  - **Webhook:**
    - `POST` with `Content-Type: application/json`, `User-Agent: hortix/<version>`, `X-Hortix-Event: <kind>`, and `X-Hortix-Signature: sha256=<hex HMAC-SHA256 of the body>` when a signing secret is set.
    - Any 2xx counts as success. Follow no redirects. A response body is read up to 4 KiB, for the error only.
  - **Errors** stored in `last_error` or returned by `SendTest` are cut to 300 characters, and the channel's password and signing secret are removed from them.
  - **API:**
    - `POST /notifications/{id}/test` (admin) returns 204, or 502 with the send error as detail. Audit action `channel.test`.
    - The channel view gains `last_delivery: {at, status, error}|null`.

- [ ] **Step 1: Write failing tests.**
  - `TestRoute`: job events go to the policy's channels filtered by `events`; agent events go to all subscribed channels; a job without an effective policy sends nothing.
  - `TestEmitDedupes`.
  - `TestRender`, a table per kind and language: the subjects above, the link with and without `PublicURL`, and the webhook JSON shape compared field by field.
  - `TestEmailSender`, against an in-process fake SMTP server (`net.Listener`): STARTTLS with a test certificate, auth, headers, a UTF-8 subject in German, and an error on refused auth.
  - `TestWebhookSender`, with `httptest`: the headers, an HMAC that verifies, a 500 is an error, a redirect is not followed.
  - `TestDispatcherRetriesAndGivesUp`: with a fake clock and a failing sender, the attempts land at +1 m, +5 m, +15 m, +1 h and +6 h; the 6th failure is `failed`; a success at attempt 3 is `sent`.
  - `TestDispatcherSurvivesRestart`: a pending row is sent once by a second dispatcher on the same DB.
  - `TestSendErrorsCarryNoSecret`: a sender error that echoes the password is stored without it.
  - `TestChannelTestRoute`: 204 with a fake sender; 502 with its detail.
- [ ] **Step 2: Run** `go test ./internal/notify/... ./internal/api/...`. Expected: FAIL.
- [ ] **Step 3: Implement.** Wire `notify.Service` into `hubProc` and `api.Deps`, and run the dispatcher with `g.Go` in `serve`, stopping on `gctx`.
- [ ] **Step 4: Run** `make lint test api-gen`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(notify): deliver notifications by e-mail and webhook with retries`.

### Task 5: Run failure and recovery events

**Files:**
- Create:
  - `internal/notify/{jobstate.go,jobstate_test.go}`;
  - `internal/store/migrations/00013_job_alerts.sql`.
- Modify:
  - `internal/runs/ingest.go` and tests;
  - `internal/hub/sink.go` and tests;
  - `internal/hubrpc` (only if the sink interface changes);
  - `internal/hubserver/serve.go`.

**Interfaces:**
- Consumes: Task 4 `notify.Service.Emit`.
- Produces:
  - `runs.Service.RunResult(ctx, agentID, m) (Ingested, error)`, with `type Ingested struct { New bool; Run Run; Previous *Run }`.
    - `New` is true only when this call stored a final status for the first time.
    - `Previous` is the job's newest final run before this one.
    - Update every caller.
  - `hub.Sink` gets `Alerts interface { RunFinished(ctx, agentName string, ing runs.Ingested) }`. It calls it only when `New` is true, after storing. A failure there is logged and never returned to the stream.
  - `notify.Service.RunFinished(ctx, agentName string, ing runs.Ingested)` and `notify.Service.JobOutcome(ctx, key runs.JobKey, agentName string, status runs.Status, ev Event)`:
    - The status is failing when it is `failed`, `partial` or `missed`.
    - When failing and the job's alert state is not failing, or its `last_alert_at` is at least 24 h old, it emits `run_failed` (or `run_missed` for `missed`) with dedupe key `run:<run-id>` and sets `failing_since` and `last_alert_at`.
    - When it is `ok` and the state is failing, it emits `run_recovered` and clears the state.
    - `skipped_busy` changes nothing.
  - Migration `00013`: `job_alerts(agent_id TEXT NOT NULL, job TEXT NOT NULL, failing_since INTEGER NULL, last_alert_at INTEGER NULL, PRIMARY KEY(agent_id, job))`.

- [ ] **Step 1: Write failing tests.**
  - `TestRunResultReportsNew`: the first final report is New with `Previous` set; a duplicate is not New.
  - `TestSinkCallsAlertsOnce`.
  - `TestFailureAlertsAreDeduplicated` (table over a run sequence with a fake clock):
    - ok, failed, failed (+1 h), failed (+25 h), ok gives `run_failed`, (none), `run_failed` (reminder), `run_recovered`;
    - partial counts as failing;
    - missed then failed (+1 h) gives one `run_missed` only;
    - skipped_busy changes nothing.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make lint test`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(notify): alert on failing jobs and on their recovery`.

### Task 6: Monitor: missed runs and offline agents

**Files:**
- Create:
  - `internal/monitor/{monitor.go,missed.go,offline.go}` and tests;
  - `internal/store/migrations/00014_monitor.sql`.
- Modify:
  - `internal/runs/{runs.go,ingest.go}`: add `StatusMissed` and `func (s *Service) RecordMissed(ctx, key JobKey, expected time.Time) (Run, error)`;
  - `internal/hubrpc/registry.go`: add `func (r *Registry) OnlineSince(agentID uuid.UUID) (time.Time, bool)`, recorded at register with the stream's `Now`;
  - `internal/api/jobstate.go`: `health` treats `missed` like `failed`;
  - `internal/config/{config.go,env.go,validate.go}`: add `hub.missed_grace`;
  - `internal/hubserver/{services.go,serve.go}`;
  - `CLAUDE.md`: add `monitor` to the package map.

**Interfaces:**
- Consumes:
  - `schedule.Next`, `catalog.ListJobs`, `Job.EffectivePolicy` and `enroll.ListAgents`;
  - `runs.List` with a job filter, or a new `runs.StartedSince(ctx, key, t) (bool, error)`;
  - Task 5 `notify.Service.JobOutcome` and Task 4 `Emit`.
- Produces:
  - `monitor.Monitor{DB; Catalog; Runs; Enroll; Online interface{ OnlineSince(uuid.UUID) (time.Time, bool) }; Notify; Now func() time.Time; Started time.Time; Grace time.Duration; Tick time.Duration; Log}`.
    - `Run(ctx)` calls `Check(ctx)` on every tick. `Check(ctx) error` is exported for tests.
  - Migration `00014`:
    - `job_watch(agent_id TEXT NOT NULL, job TEXT NOT NULL, schedule_key TEXT NOT NULL, expected_at INTEGER NOT NULL, PRIMARY KEY(agent_id, job))`;
    - `agent_watch(agent_id TEXT PRIMARY KEY, offline_since INTEGER NULL, notified INTEGER NOT NULL DEFAULT 0)`.
  - **Missed rule**, per present job of a non-revoked agent with an effective policy and a known time zone (the others lose their `job_watch` row):
    1. The key is `policy-id|schedule|tz`. With no row, or a different key, set `expected = Next(schedule, tz, now)` and stop.
    2. If `now < expected + grace`, stop.
    3. If the agent is not online, or has been online for less than 2 min, stop without advancing: the offline alert covers the gap.
    4. Advance to the newest overdue slot: while `Next(expected) + grace <= now`, set `expected = Next(expected)`. The slots skipped this way are not judged.
    5. If no run of the job started in `[expected − 5 min, expected + grace]`, any status including `skipped_busy` and running, call `RecordMissed`. It inserts a run with status `missed`, trigger `schedule`, `started_at = finished_at = expected` and no result. The run id is a UUIDv5 of `<agent-id>/<job>/<expected unix>` inserted with `INSERT OR IGNORE`, so a crash before the next step cannot record the slot twice. Then call `JobOutcome(missed)`, which uses the Task 5 dedupe key `run:<run-id>`.
    6. Set `expected = Next(expected)`.
  - **Offline rule**, per non-revoked agent:
    - `offline = !online && now − max(last_seen_at ?? enrolled_at, Started) > 5 min`.
    - On going offline when not yet notified: `Emit(agent_offline, Since = max(...))` with dedupe key `offline:<agent>:<since unix>`, then set `notified`.
    - On coming back online while notified: `Emit(agent_online)` with dedupe key `online:<agent>:<online-since unix>`, then clear.
  - The API job health treats a last final run with status `missed` as `failed`. Run views allow `status: "missed"` with a null `result`.

- [ ] **Step 1: Write failing tests**, with a fake clock, an in-memory store, a fake `Online` and a recording notifier.
  - `TestMissedDetected`: a daily 03:00 job with no run gives a `missed` run row and one `run_missed`, at 03:30 and not at 03:29.
  - `TestRunInWindowIsNotMissed`, a table: started 02:57, 03:00, 03:20 (late but within the grace), or `skipped_busy` gives no missed run.
  - `TestScheduleChangeResets`.
  - `TestMonitorJudgesOnlyNewestSlot`: an hourly job and a 10 h gap give exactly one missed run, for the newest slot.
  - `TestMonitorNoFalseAlarmsAfterHubRestart`:
    - The hub `Started` is now, and the agent's `last_seen` is 2 h old: no `agent_offline` before `Started + 5 min`.
    - The agent reconnects at +1 min with a run arriving at +1.5 min: no `run_missed`.
  - `TestOfflineThenOnline`: one offline event, then one online event, then nothing more.
  - `TestRevokedAgentIgnored`.
  - `TestHealthMissedIsFailed` (api).
  - `TestMissedGraceConfig`: the default is 30 m; `4m` is a validation error; `HORTIX_HUB_MISSED_GRACE=45m` works.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement.** Wire the monitor with `Started = Deps.Now()` at `serve` start, and `g.Go(monitor.Run)`.
- [ ] **Step 4: Run** `make lint test api-gen`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(monitor): detect missed runs and offline agents`.

### Task 7: Metrics and health endpoints

**Files:**
- Create: `internal/metrics/{collector.go,handler.go}` and tests.
- Modify:
  - `go.mod` (`github.com/prometheus/client_golang`);
  - `internal/config/{config.go,load.go,env.go}`: `hub.metrics_token`;
  - `internal/api/api.go`: mount the handlers on the chi router before the SPA NotFound;
  - `internal/hubserver/services.go`;
  - `CLAUDE.md`.

**Interfaces:**
- Produces:
  - `metrics.New(src Source, version string) *prometheus.Registry`, using a custom `prometheus.Collector` that reads `src` on every scrape.
  - `type Source interface { Snapshot(ctx) (Snapshot, error) }`, implemented in `hubserver` from `enroll`, `catalog`, `runs`, the registry and the notify outbox.
  - Metrics (exact names):
    - `hortix_build_info{version}` 1;
    - `hortix_agent_up{agent_id,agent}` 0|1 (non-revoked agents);
    - `hortix_job_health{agent_id,agent,job,health}`, 1 for the current health value only;
    - `hortix_job_last_run_timestamp_seconds{agent_id,agent,job}`;
    - `hortix_job_last_success_timestamp_seconds{agent_id,agent,job}`, omitted when there is none;
    - `hortix_target_latest_size_bytes{target_id,target}`;
    - `hortix_notifications{status}` with the outbox counts for `pending` and `failed`.
  - `metrics.Handler(reg, token string) http.Handler` serves `/metrics`, and `metrics.HealthHandler(src, token string) http.Handler` serves `/health`.
    - Both answer 404 when the token is empty, and 401 without `Authorization: Bearer <token>`, compared in constant time.
    - `/health` returns JSON `{"status":"ok"|"degraded","agents_offline":n,"jobs":{"ok":n,"warning":n,"failed":n,"unknown":n},"notifications_failed":n}`.
    - It is HTTP 200 when ok, and 503 when any job is failed, any agent is offline or any notification failed.
  - Config: `hub.metrics_token` is a secret (`${VAR}` or `metrics_token_file`, env `HORTIX_HUB_METRICS_TOKEN`).

- [ ] **Step 1: Write failing tests.**
  - `TestMetricsExposition`: a fixed snapshot is checked with `testutil.CollectAndCompare` against the exact text.
  - `TestMetricsAuth` (table): no token configured gives 404, a missing header 401, a wrong token 401, the right one 200.
  - `TestHealth` (table): ok gives 200, a failed job 503, an offline agent 503.
  - `TestMetricsNotServedAsSPA`: `/metrics` without a token is a 404 from the metrics handler, not the SPA's `index.html`.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make lint test`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(metrics): expose Prometheus metrics and a health endpoint`.

### Task 8: Web: SFTP targets

**Files:**
- Modify: `web/src/features/targets/{TargetForm.tsx,TargetsPage.tsx}` and their tests; `web/src/i18n/{en,de}/targets.ts`. Split `TargetForm.tsx` into `S3Fields.tsx` and `SFTPFields.tsx` if it passes ~400 lines.

**Interfaces:**
- Consumes: the Task 2 API shapes in `schema.d.ts`.
- Behaviour:
  - Create shows a type choice, S3 or SFTP. Edit shows the type read-only.
  - The SFTP fields are host, port (default 22), user, path, host key fingerprint (mono, with a hint showing `ssh-keyscan <host> | ssh-keygen -lf -`) and private key (a `SecretField` textarea, write-only, with the "set" state on edit).
  - The zod rules mirror Task 2's validation; the fingerprint regex is the same.
  - The list shows `sftp://user@host:port/path` for SFTP targets, and the existing summary for S3.
  - The save mutation keeps `gcTime: 0`.

- [ ] **Step 1: Write failing tests** in `TargetForm.test.tsx`:
  - create SFTP sends `{type:'sftp', sftp:{…}}`;
  - a bad fingerprint shows the field error;
  - edit with an empty key omits `private_key`;
  - the type cannot change on edit;
  - `secretPlaces(privateKey)` is `[]` after save;
  - a 422 on `sftp.host_key` lands on that field.

  In `TargetsPage.test.tsx`, the SFTP summary.
- [ ] **Step 2: Run** `npm test`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `npm run lint && npm test && npm run build`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(web): manage SFTP targets`.

### Task 9: Web: Notifications page and policy channels

**Files:**
- Create:
  - `web/src/features/notifications/{NotificationsPage.tsx,ChannelForm.tsx,ChannelActions.tsx}` and tests;
  - `web/src/i18n/{en,de}/notifications.ts`.
- Modify:
  - `web/src/router.tsx` (route `/notifications` under `appRoute`);
  - `web/src/ui/shell.tsx` (nav entry after Credentials, icon `Bell`, label `shell.nav.notifications`);
  - `web/src/features/policies/PolicyForm.tsx` and its tests;
  - `web/src/i18n/{en,de}/{shell,policies}.ts`;
  - `web/src/test/fixtures.ts` (`channel()`).

**Interfaces:**
- Consumes: the Task 3 and 4 API (`/notifications`, `/notifications/{id}/test`, `channel_ids`, `last_delivery`).
- Behaviour:
  - **The list** shows name, type, language, event summary ("all events" or a count), `used_by` links to policies, the last delivery (status badge, relative time, error in a tooltip) and the managed badge.
  - **Admin actions:** create, edit, duplicate, delete (refused while in use, with the policy links) and "Send test", which shows a toast with success or the 502 detail.
  - **The form** has:
    - type email/webhook (read-only on edit), name, language, and event checkboxes, where all checked means `events: []`;
    - for e-mail: host, port, security (starttls/tls/none, with a warning text for `none`), username, password (SecretField), from, and recipients (one per line);
    - for webhook: URL and signing secret (SecretField).

    The mutation uses `gcTime: 0`.
  - **Viewers** see the list without controls.
  - **PolicyForm** gets a channel multi-select like the targets select, optional.

- [ ] **Step 1: Write failing tests:**
  - the page renders both types and the last-delivery states;
  - the viewer sees no controls;
  - create email sends the exact body;
  - all events checked sends `events: []`;
  - the test button shows the success and 502 toasts;
  - delete in use shows the refs;
  - a managed channel has no edit;
  - `secretPlaces` is clean for the password and signing secret;
  - PolicyForm sends `channel_ids`;
  - the nav shows Notifications for a viewer.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `npm run lint && npm test && npm run build`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(web): add the notifications page and policy channels`.

### Task 10: Missed and offline in the UI, end-to-end checks, docs

**Files:**
- Modify:
  - `web/src/ui/status.tsx`: a run status badge for `missed`, using the failed colour;
  - `web/src/features/{overview,jobs,agents}/*` and tests;
  - `web/src/i18n/{en,de}/*`;
  - `web/e2e/{fixtures.ts}`; create `web/e2e/notify.spec.ts`;
  - `e2e/`: add an SFTP round trip, `e2e/sftp_test.go` (`//go:build e2e`);
  - `deploy/compose/{hortix.example.yml,hub.yml,all-in-one.yml}`: example `notifications`, an SFTP target, commented `metrics_token_file`;
  - `docs/development.md`;
  - `docs/plans/2026-12-08-hortix-plan-2-followups.md`: append "From Plan 4".

**Interfaces:**
- Consumes: everything above.
- Behaviour:
  - **Overview:** jobs whose last final run is `failed` or `missed` sort first, the way failed jobs already sort. The overview also shows a tile with offline hosts.
  - **Job page:** a run with status `missed` shows "Missed: expected at <time>" and no detail link to a result.
  - **Host page:** an offline agent shows "offline since <relative>", from `last_seen_at`.

- [ ] **Step 1: Write failing tests.**
  - Unit:
    - a missed run badge and text, en and de;
    - the overview ordering, with missed first;
    - the host offline text.
  - Playwright `notify.spec.ts`. The fixture starts a local HTTP receiver.
    - The admin creates a webhook channel pointing at it, sends a test, and the receiver gets a JSON body with `"event":"test"` and a valid signature.
    - The admin assigns the channel to a policy.
  - Go `TestHubAgentSFTPRoundTrip` (e2e): hub, agent and an SFTP server container; a managed SFTP target in the hub config; run-now; the archive appears under `<path>/<agent-id>/<job>/`.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement**, and update the compose examples and docs: SFTP setup with the `ssh-keyscan`/`ssh-keygen -lf` fingerprint, notification config, and metrics token plus scrape config.
- [ ] **Step 4: Run** `make lint test test-integration web-lint web-test build web-e2e image test-e2e` (with `DOCKER_HOST` set on this Mac). Expected: PASS.
- [ ] **Step 5: Commit**:
  - `feat(web): show missed runs and offline hosts`;
  - `test(e2e): cover SFTP targets and notification delivery`;
  - `docs: document SFTP targets, notifications and metrics`.
