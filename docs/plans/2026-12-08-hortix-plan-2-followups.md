# Hortix Plan 2 — follow-ups

Open items carried out of Plan 2 (hub core). Every item went through task
review or the final whole-branch review and was judged safe to defer. Items
fixed during Plan 2, including its final fix wave, are not listed here.

## Owner questions

- **Host identity, standalone vs enrolled.** A standalone agent and the CLI use
  the id in `<data>/agent-id`; an enrolled agent uses the UUID the hub issued.
  The id is the storage prefix of the archives, so a standalone host that moves
  to a hub starts a new prefix and its old archives fall out of retention.
  Should enrollment adopt the existing `agent-id`, or the hub map the old
  prefix?
- **Agent behaviour after revocation.** A revoked agent keeps running its
  cached policy and keeps redialing the hub, which rejects it. Should it stop
  scheduled runs (and stop dialing) once the hub says it is revoked?

## Final review (remaining minors)

- gRPC has no keepalive settings (server enforcement or client pings): dead
  peers linger until TCP gives up.
- A revoked agent keeps running and redialing (see the owner question); in
  all-in-one, revoking the embedded `local` agent leaves it the same way.
- Hub settings (`hub.*`) are not re-applied on reload; listeners, public URL
  and data dir need a restart.
- `pushAsync` goroutines and reload work can outlive shutdown and touch a
  closed store.
- The present-job logic and the PolicySpec building are duplicated between
  hub and catalog (and agent standalone).
- Test files over ~400 lines (see "Tests and tooling").
- A password typed into the username field lands in the `login_failed` audit
  row.
- `http.Server` has no `ReadTimeout`/`WriteTimeout`/`IdleTimeout` (only the
  header timeout).
- The 16 MiB gRPC receive limit also applies to the unauthenticated `Enroll`.
- `runs.List` optional filters cannot use an index and `LastPerJob` is a full
  scan; fix before Plan 3 lists runs in the UI. (Plan 3 Task 2:
  `TestLastPerJobUsesIndex` pins that `LastPerJob` and `LastSuccessPerJob`
  read `runs` through `runs_agent_job_started`, never by a plain table scan;
  both still visit every run row.)
- ~~Policy responses mark `keep_*` `omitempty`, so `keep_*: 0` vanishes; fix
  before Plan 3 generates client types.~~ Fixed in Plan 3 Task 2
  (`retentionView`, `TestPolicyZeroRetentionSerialized`).

## Plan 1 follow-ups (Task 1)

- `checkDestination` duplicates the `destDir` switch (`preflight.go` vs `plan.go`).
- `intoFile` doc comment has an overlong line.
- The `d == "/"` branch is untested.
- A tmpfs mount counts as covering a path destination in preflight.

## Config and secret box (Task 2)

- `${VAR}` expanding to `null`/`~` silently becomes `""` (keep it a `!!str`).
- A YAML alias bypasses the literal-secret rule.
- Map iteration makes error order non-deterministic (`load.go` secretFields,
  `validate.go` retention).
- `secretFields` is a package-level map (CLAUDE.md: no mutable package state).
- Reading a secret file wraps with `%v`, not `%w`.
- `yaml.Marshal` error dropped (`load.go:114`).
- `60e9` magic constant.
- The CLI prints a summary line after the per-error lines.
- Dead test setup in `config_test.go` (~311, 316).
- `box_test.go:52` ignores a `Seal` error; no 12–27 byte `Open` test.
- Duplicate mapping keys only hit the backstop "parse config: invalid value"
  (no path or line, `schema.go` ~223).
- Aliases are reported as "must be a single value".
- A bare int duration is rejected with "such as 60s".
- `Atoi` is stricter than YAML (`0x10`).

## Hub store (Task 3)

- The DSN `url.URL{Opaque}` does not escape `?`, `#`, `%` in the data dir.
- The rollback-failure message uses `%v` for the rollback error.
- No goose-version idempotence assertion.
- `TestTxNestedAccess` adds ~5s (waits for `busy_timeout`).
- No test proves `_txlock=immediate` prevents a read-then-write upgrade
  deadlock between two transactions.

## CA, enrollment and identity (Tasks 4–6)

- `RowsAffected` errors map to `ErrTokenInvalid`/`ErrUnknownAgent`
  (`service.go` 107, 131, 154, 181).
- The leaf `NotAfter` is not clamped to the root's `NotAfter`.
- `Token.Secret` is printable via `%v`.
- `token.go` computes the expiry twice and leaves errors unwrapped (57, 78, 81).
- CA tests miss a tampered CSR, `ErrNotReady`, the root DER in the chain and a
  malformed secret key CLI case.
- The server certificate CN is "hortix-ca server".
- `Deps.Now` is unused (set `tls.Config.Time`).
- `NewServer` accepts empty `ServerNames` and nil collaborators (opaque TLS
  failures).
- A failure after `Claim` leaves the token use consumed and a certless agent row.
- RPC tests miss revoked-agent `Renew`, renew twice with the old cert, and a
  wrong-secret token at the RPC layer.
- The `ca_test` "no agent SAN" case is mislabelled.
- `CheckAgentName` passes U+2028/U+2029.
- `oldSerial` is read before the `ok` check.
- CI codegen check ignores untracked files and does not clean stale files.
- Auth rejection logs Info for every certless client (noise); rejected tokens
  and `Renew` `ErrUnknownAgent` log nothing.
- `toAttrs` does an unchecked `kv[i].(string)`.
- Context cancel in the middle of `Claim` consumption is unverified.
- An existing agent dir's mode is not tightened to 0700.
- Agent `Enroll` does not verify the issued cert against the pinned CA, EKU and
  SAN (as `swapCert` does) and writes the raw `ca_pem` (all blocks trusted).
- `CacheKey` panics and re-marshals on every call.
- Unused `caPEM` field.
- An identity parse error drops `ErrMalformed`; the final `LoadIdentity` error
  is unwrapped.
- A non-NotExist `Stat` error lets `Enroll` proceed (token consumed).
- `time.Now`/`leaf.Verify` use the wall clock.
- `Dial` ignores its ctx (document it).
- Identity test hygiene: ignored `ReadDir` error, `_ = other`, no
  corrupt-content `LoadIdentity` cases.
- A renewal issued in the same second as its predecessor leaves both certs
  valid until expiry (fails safe).

## Stream and inventory (Task 7)

- A cut or superseded stream can end `Internal` instead of its cause when ctx
  cancels in the middle of a Sink call.
- Same-millisecond inventories leave a dropped job "present".
- Heartbeat clamp and default are untested; `Cut` is tested with one stream only.
- `RunStream` can return a non-ctx `Sleep` error.
- `fail()` logs a real Sink failure at Debug when ctx happens to be done.
- A Sink-internal deadline maps to `DeadlineExceeded`, not `Internal`.
- The push timer uses the real `time.NewTimer`, not the injected clock.
- No test asserts that abandoned sends never reach the transport.
- A first-phase push timeout says "delivery unknown" though nothing was sent.

## Catalog (Tasks 8, 15)

- Ignored `List` errors in `reconcile_test.go` (152, 170, 259, 274, 388).
- CRUD tests are scripted, not table-driven.
- No check that `job_policies` survive a managed policy rename.
- `Effective` takes the write lock (immediate transaction).
- The policy revision is a sha256 over plaintext secrets: keep it opaque, never
  expose it next to low-entropy secrets.
- `Effective` of an unknown agent returns the default-only policy.
- `renameAway` "<name> (<id>)" is unchecked: a raw UNIQUE error (not
  `ErrInvalid`) if a row already has that exact name.
- Config names may contain NUL/control characters (the placeholder relies on
  none).
- The settings row is written on every reload.
- `setDefaultPolicy` reads the policy after commit (an error after a committed
  change skips audit and push): read it first.
- The credential delete audit has an empty user.
- `target.update` audit rows are not checked for secrets; no API test for the
  managed credential 409.

## Hub key (Task 9)

- `RevealOnce` returns `ErrAlreadyShown` when the shown row is absent
  (crash-only state).
- Generate/seal errors drop non-secret causes.
- Test bubble sort → `slices.Sort`; `TestDeleteSetting` subtests are
  order-dependent; no `SwapSetting`-from-empty test.

## Policy push and cache (Task 10)

- `PushAgent` computes `Effective` before the `Online` check (wasted write-lock
  work for offline direct calls).
- `PushAgent` does not check `revoked_at`.
- `PolicyAck` for an unknown agent is silent.
- Cache tests lack tamper and truncation cases.
- A test writes the fake registry map without its mutex.
- `policy.go`'s interface comment does not mention the delivery package.

## Agent scheduler, executor, outbox (Task 11)

- `json.Marshal(manifest)` error dropped silently (`executor.go` ~236).
- `OnStart`/`OnDiscover` hooks run synchronously: document "must not block".
- The scheduler waits one long `clk.After` per firing; wall-clock steps or
  suspend shift the fire time (cap the wait at ~1m and recompute).
- Executor tests need ≥1 GiB free in `TMPDIR` (runner `MinFreeBytes` not
  overridable).
- Duplicate "remove local archive" warning when both jobrun's and the
  Executor's removal fail; the removal-failure branch is untested.

## Agent session and runs (Task 12)

- `sendBounded` timeout is untested and not injectable; after a timeout,
  queued sends may deliver an older Inventory after a newer one.
- `RunStarted` with a foreign agent's `run_id` is dropped without a Warn (reuse
  `checkOwner`).
- The unspecified status/trigger Warn repeats on duplicate deliveries.

## Auth (Task 13)

- `SetupToken` mints and persists a token when users exist; an old logged
  token stays valid forever.
- The dummy hash is built lazily, so the first unknown-user login pays two
  argon2 runs (one-shot enumeration signal): warm it at hub start.
- No concurrent `Complete` test.
- Long-lived streams (SSE/websocket) would keep their connect-time role:
  re-check the session periodically if any are added.

## REST API (Tasks 14, 15)

- `readRoutes` lack access-level assertions; `DELETE /session` without a cookie
  (401) is unasserted.
- Token `expires_at` is computed from the API clock: return `Token.ExpiresAt`.
- `TestNoSecretsInResponses` lacks the session cookie and the setup token.
- A 504 run-now is not audited (delivery unknown).
- The reload error contract is only a comment (a typed error would enforce it).
- `GET /jobs/{agent}/{job}` loads `LastPerJob` for all jobs.
- The `ErrSetupDone` → 409 branch is untested.
- The refreshed cookie's `Secure` attribute is not asserted in
  `TestSessionCookieRefresh`.

## Hub server, modes and deployment (Task 16)

- An orphan unrevoked `local` agent row is left if sign/register/persist fails
  after `RegisterLocal`.
- Reload can leave a mixed state: a failed user reconcile after the catalog
  committed keeps the old users and settings; a failed `keep_private_key` or
  push answers 422/500 though the new config is active (documented on
  `reload`).
- No test for the opaque reload branch ("reload failed: see hub log").
- `grpc_listen` bound to a specific non-loopback IP makes the embedded agent
  retry forever without a clear error.
- `grpc.Server.Stop` does not wait for handlers, which may write after the
  store closed (add `grpc.WaitForHandlers(true)`).
- `serverNames` keeps the brackets of "[v6]" without a port.
- A zero `ShutdownBudget` (the default path) is only covered by e2e.

## Left by the final fix wave

- A standalone agent's SIGHUP reloads only the policy; other agent settings
  (data dir, discovery interval, helper image) need a restart, and new
  schedules take effect at the next discovery pass.
- A run-now for a job that vanished returns `ErrUnknownJob` but does not
  refresh the job set (scheduled firings do).
- `PolicyPusher` keeps one small lock entry per agent it ever pushed to.
- Run-time discovery in `RunNow` runs synchronously on the agent session's
  receive goroutine with no time limit; a hung Docker daemon blocks hub
  message handling and reconnects. Bound it (e.g. 30s, then fall back to the
  snapshot) or run RunNow off the receive goroutine.
- `PolicyPusher` recheck goroutines (stale-ack re-push) are not awaited at
  shutdown; add them to the shutdown WaitGroup together with `pushAsync`.
- ~~`internal/api/jobs.go`: the doc comment of `job` now sits above
  `policyApplies`; move it back.~~ Fixed in Plan 3 Task 2.

## Tests and tooling

- Test files over ~400 lines from this plan: `hubrpc/stream_test.go`,
  `hubrpc/hubrpc_test.go`, `agent/executor_test.go`, `agent/scheduler_test.go`
  (Plan 1's are listed in its follow-ups); split when next touched.
- Lint findings under the `e2e` build tag (revive context-as-argument, G204).
- e2e HTTP calls use `http.DefaultClient` without a timeout.
- Implementation was written before tests in Tasks 2, 5 and 6 (process note;
  from Task 7 on, RED output was captured).

## From Plan 3

### API contract

- The SPA tells some errors apart by matching English problem `detail`
  strings: `invalid code` (login TOTP step), `agent offline` and `no policy
  applies to the job` (run now), and the two 410s of the one-time reveals
  (enrollment token, hub private key). Give these problems a `type` URI or a
  code field and match that instead.
- In-use refs of jobs carry the agent name, not its id, so the SPA links a
  job ref only when exactly one agent has that name.

### User documentation (Plan 6)

- `hortix user reset-totp <username>` needs `HORTIX_SECRET_KEY` in its
  environment: run it in the hub container (`docker exec <hub> hortix user
  reset-totp ...`), which inherits it.
- Config adoption re-enables a user that was disabled through the API: the
  config file is authoritative for the users it declares.
- Someone who knows a user's password can keep that user's TOTP locked
  (repeated wrong codes, up to 1 h per lock); an admin reset or the CLI
  reset clears it.
- Web UI over plain http: leave `hub.public_url` unset. With an https public
  URL the session cookie is Secure and the UI must be opened at that address.

### Remaining minors

- `getJob` runs `LastPerJob` and `LastSuccessPerJob` over the whole runs
  table to answer for one job (`internal/api/jobstate.go`), and the job page
  polls it.
- `AgentBySerial` uses a hand-written scan that returns a partial `Agent`
  (`internal/enroll/service.go`).
- `RunDetail` does not check that the run belongs to the agent and job in the
  URL.
- A no-op user edit still toasts "updated"; a no-op TOTP reset still audits
  `user.totp_reset`.
- `useBlocker` re-registers on every render (inline arrow functions), and
  `tryLeave` waits a fixed 50 ms.
- `?agent=<nil uuid>` on `GET /jobs` returns every job (`uuid.Nil` doubles
  as "no filter").
- `LatestUploadSizes` reads at most the newest 50 ok or partial runs per job;
  a target a job last uploaded to before that window counts 0 for it. An
  ingestion-time "latest upload per job and target" table would make it exact
  and cheaper if that ever matters.

## From Plan 4

Minors from the Plan 4 (operations) task reviews, judged safe to defer.
Known limitations of missed runs and offline hosts are documented in
`docs/development.md`.

### Notifications

- The outbox is never pruned: sent and failed rows stay, and the count
  queries behind `/metrics` and `/health` grow with it (low volume, given the
  de-duplication).
- One slow channel holds the whole dispatcher tick: channels are sent to
  concurrently and the rows within one channel in order, but the tick waits
  for the slowest channel (each send up to the 30 s timeout).
- Delivery is at least once: a hub that stops after a send but before
  recording it sends again.
- Error scrubbing misses encoded forms of a secret (URL- or
  base64-encoded); a long `To` header is not folded.
- The webhook signing secret can't be removed through the API (an empty
  value keeps it); delete and recreate the channel.
- `restore_finished` and `restore_failed` are offered in the channel's event
  list but not emitted yet.
- A job missing from the catalog when its run is ingested is marked failing
  without an alert.
- An alert in flight at shutdown may be lost: the reads and the alert after
  a stored result are cut (logged as WARN) 1 s before the shutdown budget
  ends, and the agent's resend of the stored result is not new. A stored run
  that can't be read loses its alert the same way (logged as WARN). A
  startup reconcile of `job_alerts` against each job's last final run would
  recover both.
- `PublicURL` and `Version` are fixed at hub start: a reload doesn't change
  the links in notifications or the webhook `User-Agent`.
- Updating a policy reads the channels it keeps outside the update
  transaction (a concurrent change can be lost); `ChannelSecrets` errors
  carry a doubled prefix; a password without a username is dropped silently;
  `internal/catalog/channels_test.go` is past the 400-line split signal.

### Missed runs and the monitor

- A retry after the slot cursor advanced can leave a missed row without an
  alert.
- `TestHubWiresMonitor` does not exercise `serve`.

### SFTP targets

- No transfer deadline or SSH keepalive: a server that stalls mid-transfer
  can hold the upload (and the job) indefinitely.
- A transient error during a host-key-family re-dial is reported as a
  mismatch.
- `List("")` does not follow symlinks below the root (keys come back under
  the real path); the non-POSIX rename fallback (remove, then rename) is not
  atomic.
- The API body's SFTP `port` has no minimum/maximum in the OpenAPI schema
  (the request is still validated, 1–65535).

### Tests

- `TestHubAgentRoundTrip` failed once in a full `make test-e2e` run (Plan 4,
  Task 10 verification): Docker killed the hub (exit 137) on `docker stop`.
  Cause (final review): after the gRPC grace, the hard `Stop` still waited,
  without a bound, for every stream handler, and a handler can be busy with
  the detached work after a stored result (reads up to 10 s, the alert up
  to 10 s, serialized on the notify service's alert lock, plus SQLite's 5 s
  busy timeout), so shutdown could outlast the 8 s budget and Docker's 10 s
  stop timeout. (`store.Close` was wrongly suspected: `sql.DB.Close` does
  not wait for connections in use.) Fixed: that work now runs under a hub
  drain context that shutdown cancels 1 s before the budget ends, and the
  wait for the handlers is bounded by the budget. The e2e test now sends
  SIGQUIT to a hub still running 9 s after SIGTERM, so a future hang shows a
  goroutine dump in the test log.

### Web UI

- `SecretField` spreads its input props onto a `<textarea>` through a cast;
  its prop type could be a union of the input and textarea props.
- An IPv6 SFTP host is shown unbracketed in the `sftp://` summary.
- The SFTP port field accepts leading zeros (normalised when sent).
- A policy channel id that is not in the loaded channel list has no
  checkbox and can't be unchecked; the hub's 422 lands on the picker.
- E-mail recipient addresses aren't shape-validated in the browser: "a@x,b@x"
  on one line becomes one bad recipient, which the hub rejects with 422.
- Event kinds the UI doesn't know (a future hub) are dropped from a channel
  on its next save.
- No test checks that "Send test" is disabled while its request is pending.

## From Plan 5

Minors and accepted costs from the Plan 5 (restore from the UI) task
reviews, judged safe to defer. Known limitations of restores are documented
in `docs/development.md`.

### Planning

- Planning an archive the hub has no manifest for downloads and decrypts the
  whole archive on the host. A manifest sidecar file next to each archive
  would avoid the full download.

### Agent

- A corrupt restore result file found at connect is skipped, and the set of
  finished restores lives in memory only: a `RestoreRun` delivered again
  after an agent restart would run the restore again. Both rely on the hub
  never re-sending `RestoreRun` for a restore that is no longer active;
  persist the finished restore ids to drop that reliance.
- An agent shutdown during a restore can outlast the 2 min
  `stop_grace_period` in the worst case (the 90 s drain expires while the
  containers are being started, then the start is cancelled).
- Old agents without restore support ignore `RestorePlan`; gate on the
  agent's version or a capability, and have an agent with a nil
  `RestoreHandler` answer `RestorePlanned{error}`.
- Bound the concurrent `RestorePlan` downloads per agent.

### Hub

- A restore marked `running` whose host reconnects before `RestoreRun` is
  pushed is marked `interrupted` by the host's in-flight report from the new
  connection, although the host then runs it. Its result now ends it
  (`finished` or `failed`), but meanwhile it shows a wrong `interrupted`
  state and raises an extra `restore_failed` notification. Mark interrupted
  only restores whose `RestoreRun` went out before the connection, not
  those started before it.
- The registry should return a distinct "not sent" error when a push is
  abandoned before it acquired the stream, so Start can revert to planned.
- A dead but not revoked host keeps a running restore until it reconnects
  or is revoked.
- A revoke landing between Start's `MarkRunning` and its push marks the
  restore `interrupted` (with a `restore_failed` notification) although
  nothing ran, and Start answers 500 because its revert finds the row no
  longer running. Treat that revert `ErrState` as "already ended" and return
  `ErrAgentOffline`, or take the orchestrator mutex in `AgentRevoked`.
- Reconcile stale running run rows on reconnect (an agent crash mid-backup
  leaves the run running and blocks restores with "the job is running").
- Expose a safety backup's manifest entries in the archive listing, so a
  partial restore from it does not need a plan first.
- The restore notification labels the restore id as the run and links the
  job page instead of `/restores/<id>`.
- A planning or running restore whose message was lost on a connection that
  opened before the restore was created waits for the next reconnect (or,
  when planning, the 15 min expiry).
- The archive listing's cross-check decodes every ok and partial run of the
  job on each listing; its cost grows with the run history.
- A result overwrites the restore's `started_at` with the host's clock, so a
  final row mixes the hub's and the host's clocks. Keep the hub's start time
  if a later change compares final rows.
- `HubKeyKept` decrypts the hub key on every restore read, i.e. every 2 s
  per open restore page; cache the answer until the key changes.

### API

- The restore bodies bound only `key` with a `maxLength`; the other strings
  rely on the body size cap and the orchestrator's validation.
- `GET /jobs/{agent}/{job}/archives` answers 200 with empty lists for an
  unknown agent id (archives of revoked hosts must stay listable), so a
  mistyped id shows an empty listing instead of a 404.

### Web UI

- "Plan again" does not check whether planning is possible and relies on the
  hub's 409 banner.
- Show "host offline" next to a running restore.

## From the Brix UI move

Gaps in Brix 1.2.0 that the move of the web UI onto Brix
(`docs/plans/2026-12-10-hortix-brix-ui.md`) worked around in Hortix. Each
is a candidate for Brix itself; once Brix covers one, the Hortix piece
goes.

### Hortix pieces Brix lacks

- **Auth frame.** Brix has no frame for the pages before sign-in;
  `web/src/ui/auth-shell.tsx` puts the mark, the language switch and a
  narrow Brix `Card` together.
- **Secret field with reveal.** Brix has no write-only secret input;
  `web/src/ui/secret-field.tsx` is a `FormField` with an `Input` (or a
  masked `Textarea`) and a reveal `Button`, plus the "a value is set" hint.
- **Delete dialog with in-use refs as links.** `web/src/ui/delete-dialog.tsx`
  is a plain Cancel/Delete confirm on Brix `Dialog` whose in-use 409 lists
  the referencing items as router links (`ErrorBanner`). Brix's
  `ConfirmDialog` takes no such body. (The typed-name confirm of the old
  dialog was dropped by ruling; it is not a gap.)
- **Router link list.** `web/src/ui/ref-list.tsx` lists `used_by` refs as
  TanStack Router links styled with Brix colour roles and focus ring.

### Brix API gaps

- **react-hook-form binding.** Brix `Input` and `Textarea` are
  controlled-only (`value`/`onValueChange`), so text fields bind through
  `bindText(form, name)` (`web/src/lib/formBinding.ts`) instead of
  `register`.
- **SelectField cannot render an option with value `''`.** The policy
  picker (`PolicyCard`) uses a `':default'` sentinel for "the default
  policy" and maps it back.
- **RelativeTime** has a `locale` prop and shows the exact time in a
  tooltip, but with `focusable={false}` (as in tables) the exact time is
  unreachable by keyboard, and screen readers only get it while the
  tooltip is open.
- **Archive timestamps** are shown as raw ISO 8601 with offset (as on
  main); a friendlier format is a follow-up.
- **Timeline** has no time format option; the restore page adds the clock
  time through the action slot.
- **Flat DataTable cannot name its `<table>`**: `aria-label` lands on the
  outer box. `JobsTable` sets the name on the table element in a layout
  effect.
- **PageHeader has no page-level layout**: its head is inset for heading a
  card. The shell drops the inset with a rule on `[data-slot=page-head]`
  (pinned by `ui/shell.test.tsx`).
- **CopyField cannot wrap a long value.** `web/src/ui/labelled-copy.tsx`
  wraps tokens and keys by addressing CopyField's `data-slot` names
  (`copy-field-box`, `copy-field-value`); a rename in Brix silently drops
  the wrap.
- **UserMenu takes no children**, so the `AppearancePicker` sits below it
  in the navigation footer instead of inside the menu.
- **No CSP-safe boot script.** `index.html` carries a static `class="dark"`;
  a user who stored light mode sees one dark frame before
  `startAppearance()` switches the mode.
