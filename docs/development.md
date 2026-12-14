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

### Brix and the Hortix theme

The pages are built from the Brix design system (`@noix-dev/brix-react`,
with `@noix-dev/brix-core` and `@noix-dev/brix-tokens`, pinned exactly).
Pages import Brix components directly; there is no wrapper layer.
`web/src/ui/` holds only Hortix's own pieces that Brix lacks (the auth
frame, the secret field, the delete dialog with in-use refs, the status
badges, the managed badge, the mark, ...), and
`web/src/ui/noWrappers.test.ts` fails when a file there re-exports a Brix
component, is no longer imported, or when a hand-made notice box or a
pre-Brix colour utility (`bg-ink`, `text-ok`, ...) comes back. Notices use a
Brix `Callout` with the matching tone.

- **Theme.** `brand/brix-theme.css` binds every role of Brix's token
  contract for the `hortix` theme, light and dark. `web/scripts/brand.mjs`
  copies it (with `brand/tokens.css`, the mark and the favicons) into
  `web/src/styles/` before dev, test and build; the copies are git-ignored,
  so edit the file in `brand/`. Gold is the primary role and never a status:
  states use success, warning, destructive and muted.
- **Theme check.** `web/src/styles/brixTheme.test.ts` runs Brix's theme
  check (`@noix-dev/brix-tokens/theme-check`, contrast and completeness)
  over the theme, and holds the dark block to the brand tokens. The dark
  muted foreground is `#9CA3AF`: the brand's `#6B7280` fails the check on
  the ink background.
- **One CSS file.** `web/src/styles/index.css` is the only stylesheet. It
  imports Tailwind, then Brix's tokens, the Hortix theme and Brix's
  component styles, in that order, so all of them share one Tailwind root.
  Do not import Brix CSS anywhere else. Colours come from the Brix roles
  (`bg-background`, `bg-card`, `text-muted-foreground`, `text-primary`,
  `text-success`, ...).
- **Appearance.** `web/index.html` starts as
  `<html class="dark" data-brix-theme="hortix">` (no inline boot script,
  for the CSP). `startAppearance()` (`web/src/lib/appearance.ts`) applies
  the stored choice before the first render. Brix's `AppearancePicker`,
  below the user menu, stores it in `localStorage` under the `hortix` prefix:
  `hortix.mode` (`light`, `dark` or `system`; missing or unusable means
  dark, never the OS scheme unless `system` was chosen) and `hortix.theme`
  (only `hortix` exists). The UI language is stored separately as
  `hortix.lang`.
- **Brix's own words** (close, pagination, copy confirmation) follow the UI
  language through `web/src/i18n/BrixLabels.tsx`.

Brix gaps Hortix works around are listed in
`docs/plans/2026-12-08-hortix-plan-2-followups.md` ("From the Brix UI
move").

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
- `notify`: a webhook channel pointing at a local receiver (the `receiver`
  fixture), a signed test message, and the channel assigned to a policy.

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

## Go end-to-end tests

`make test-e2e` runs `e2e/` against the `hortix:dev` image (`make image`
first; the tests skip without it) and a real Docker daemon:

- `TestBackupRestoreRoundTrip`, `TestStandaloneAgent`: backups to MinIO
  and a restore, without a hub.
- `TestHubAgentRoundTrip`: hub and agent, run now, a scheduled run while the
  hub is down, revoke.
- `TestHubAgentRestoreRoundTrip`: hub, agent and an app with a labelled
  volume; run now, change the volume, then plan and start a restore of the
  run's archive through the REST API, as the web wizard does. It checks the
  volume's old contents, the restarted app, the safety backup in the bucket
  and in the archive listing, the `restore.start` audit entry, and that no
  backup ran during the restore unless as `skipped_busy`.
- `TestHubAgentSFTPRoundTrip`: hub, agent and an OpenSSH server
  (`linuxserver/openssh-server`, pinned by tag) on one network, with a
  managed SFTP target in the hub config; run now puts the archive under
  `<path>/<agent-id>/<job>/` on the server. The host key fingerprint is read
  at test time with `ssh-keyscan | ssh-keygen -lf -` inside the server
  container; host-key checking is never turned off.

With Docker Desktop on macOS, point testcontainers at the user socket:
`DOCKER_HOST=unix://$HOME/.docker/run/docker.sock make test-integration
test-e2e`.

## SFTP targets

An SFTP target uploads to `<path>/<agent-id>/<job>/` on an SSH server with
key authentication. The agent connects; the hub never does.

- **Key:** an unencrypted OpenSSH or PEM private key
  (`ssh-keygen -t ed25519 -N '' -f sftp_key`); put the `.pub` line into the
  server user's `authorized_keys`. Encrypted keys are refused. In the config
  file it comes from `private_key: ${VAR}` or `private_key_file`; in the UI
  the field is write-only and masked while typing, except in Firefox, which
  ignores `-webkit-text-security`.
- **Host key:** `host_key` is the SHA256 fingerprint of one of the server's
  host keys, checked on every connection. Get it with
  `ssh-keyscan -p <port> <host> | ssh-keygen -lf -`; any printed `SHA256:`
  line works, since the client re-dials once per key family (ED25519, ECDSA,
  RSA) until one matches. There is no trust-on-first-use: a mismatch fails
  the run with the expected and the received fingerprint, and nothing is
  uploaded, listed or deleted. Servers that offer only SHA-1 `ssh-rsa`
  signatures are not supported.
- **Uploads** go to `<archive>.partial` and are renamed when complete. An
  interrupted upload can leave a `.partial` file, which is never listed, so
  retention ignores it; remove such files by hand.

## Notifications

Channels are e-mail (SMTP with `starttls`, `tls` or `none`; a login over
`none` is refused unless the host is loopback) or a generic webhook (a JSON
`POST`; with a signing secret, `X-Hortix-Signature: sha256=<hex HMAC-SHA256
of the body>`, plus `X-Hortix-Event` and `X-Hortix-Delivery`). The channel's
`language` (`en`, `de`) picks the texts. Policies route their jobs' events
(`run_failed`, `run_missed`, `run_recovered`) to their channels;
`agent_offline` and `agent_online` go to every channel; a channel's `events`
filters both. A restore that finishes raises `restore_finished`, one that
fails or is interrupted `restore_failed` (a failed plan raises nothing: it
changed nothing); both are routed like the job's run events.

- **Delivery:** every event is written to an outbox in the hub's database
  and sent by a dispatcher with a 30 s send timeout. A failed send is retried
  after 1 min, 5 min, 15 min, 1 h and 6 h; the 6th failure marks the delivery
  `failed`. The Notifications page shows each channel's last delivery and
  error (never a secret). Delivery is at least once: a hub that stops right
  after a send but before recording it sends again, so a receiver may see a
  duplicate (`X-Hortix-Delivery` is stable per delivery, for de-duplication).
- **Failing jobs:** a job that starts failing (failed, partial or missed)
  alerts once, then reminds at most every ~24 h while it keeps failing (a
  failure up to 1 h short of 24 h after the last alert still reminds, so a
  daily job whose run lands a little early reminds daily, not every other
  day), and sends one `run_recovered` when a run is ok again.
- **Send test** sends a `test` event at once, outside the outbox and the
  retries.

## Restore from the web UI

An admin restores from a job's page: "Restore" on an archive opens the
wizard (archive, selection, target host, confirmation, progress). The hub
orchestrates; the target host's agent does the work with the same engine as
`hortix restore`. The hub never decrypts an archive.

- **Archives** come from listing the job's storage targets (30 s per
  target, all at once), cross-checked with the run history. An archive has
  a known manifest (`has_manifest`) when its run reported one or it is the
  safety backup of an earlier restore.
- **Planning:** the hub stores the restore as `planning` and sends the plan
  request to the target host, which maps the archive's entries onto its own
  containers of the same job and answers with the plan's lines (what is
  replaced or dropped and recreated, what is stopped, what is skipped):
  `planned`, or `plan_failed` with the reason (for example "nothing to
  restore" when no entry maps). A restore still `planning` after 15 min
  reads as `plan_failed` ("the host did not answer"); one the host lost
  across a reconnect ends `plan_failed` too. Planning changes nothing.
- **Start:** the admin types the job name to confirm (the API rejects any
  other text with 422). The hub refuses with 409 when the host is offline,
  the job is running, another restore of the job on that host is active, no
  policy applies to the job there, or the archive's storage target was
  deleted. Otherwise the restore is `running` and the host downloads,
  verifies, takes the safety backup, stops the job's containers, restores
  entry by entry and starts the containers again, reporting each stage. It
  ends `finished` or `failed`; a failure after containers were stopped says
  so (`left_stopped`).
- **Only the confirmed plan runs:** the start carries the plan lines the
  admin confirmed. The host builds the plan again from its containers at
  that moment and, if it reads differently (a skipped service now has a
  container, a container joined or left the job), fails the restore with
  "the host changed since the plan; plan again; nothing was changed"
  before it takes the lock or touches anything. A plan does not expire;
  this check is what keeps an old plan from doing something else.
- **One operation per job:** the host holds the job's lock for the whole
  restore. A backup running at the start fails the restore with "job <job>
  is busy; nothing was changed"; a backup scheduled during the restore is
  recorded `skipped_busy`.
- **Key:** when the hub keeps its private key, nothing is asked. Otherwise
  the wizard asks for the key file when the restore starts (and already
  when planning, if the hub does not know the archive's manifest). The key
  goes to the host inside the one message that needs it and is held in
  memory for that request only: it is never stored, logged, audited or
  returned, on the hub or the host.
- **Safety backup:** before it writes, the host backs up the whole job (not
  only the chosen entries) to the targets of the job's policy on that host,
  under `<agent-id>/<job>/pre-restore/`. These archives are outside GFS
  retention; the job's next normal run deletes those older than 7 days. The
  restore page links to its safety backup, which can itself be restored.
- **Interrupted:** a host that restarts during a restore no longer has it
  in flight when it reconnects; the hub then marks it `interrupted` ("the
  host restarted during the restore; containers may be stopped, check the
  host"). A result the host buffered before the reconnect wins over that.
  When the agent itself shuts down mid-restore, it stops at once if no
  container was stopped yet, and otherwise lets the restore finish for up
  to 90 s before it cancels it (the error then starts with "the agent shut
  down during the restore").
  The host's result is the truth: a restore the hub marked `interrupted`
  that the host still finishes (it reconnected before the hub saw its
  result, a race around the reconnect) moves on to `finished` or `failed`
  when the result arrives, and that result is notified as well.
- **Revoked host:** revoking a host ends its active restores at once: a
  `running` one becomes `interrupted` (notified), a `planning` one
  `plan_failed`, so none stays active and polled forever.
- **Audit and notifications:** a start writes `restore.start` (object
  `<target-agent-id>/<job>`) to the audit log; the end raises
  `restore_finished` or `restore_failed`.

Known limitations:

- The target host must have a job of the same name; restoring into a
  renamed job needs the CLI (`hortix restore --from-job`).
- A started restore cannot be cancelled.
- The pre-restore archive of a job that never runs again is not cleaned
  up; delete it from the target by hand.
- An archive the hub has no manifest for (made without the hub, or before
  its run history) needs the key to plan, and the host downloads the whole
  archive to read the manifest; that download must finish within the
  15 min planning window, or the restore reads as `plan_failed`.
- The safety backup covers the whole job, so a restore from the UI fails
  with "nothing was changed" when any part of the job cannot be backed up
  (a database that does not dump, a target that refuses the upload). Fall
  back to the CLI's `hortix restore --no-safety-backup` on the host.
- After an agent crash during a backup, the hub may keep that run as
  running and refuse a restore with "the job is running" until a newer run
  lands; use "Run now" on the job to get one.

## Missed runs and offline hosts

The hub's monitor checks every minute:

- **Missed run:** a scheduled slot with no run that started within
  `hub.missed_grace` (default `30m`, at least `5m`, env
  `HORTIX_HUB_MISSED_GRACE`; a reload applies a change) is recorded as a run
  with status `missed` (no result) and raises `run_missed`. It makes the job
  failed. Runs that start up to 5 min early still count for the slot. Slots
  are judged only for agents that have been connected for at least 2 min (so
  their buffered results have arrived), and after a long gap only the newest
  overdue slot per job.
- **Offline host:** an agent without a connection for 5 min raises
  `agent_offline`, and `agent_online` when it is back. Offline time counts
  from the later of its last contact and the hub's start.

The UI shows a missed run as "Missed: expected at <time>" without a detail
page, sorts jobs with a failed or missed last run first, lists the offline
hosts on the overview, and says since when a host is offline on its page.

Known limitations:

- A schedule more frequent than the grace plus 5 min cannot flag a single
  missed slot: the next run falls inside the window and covers it.
- After a hub restart, an agent that was already down is reported offline
  "since" the hub's start, not since its real last contact.
- A real result that arrives in the same instant a slot is recorded missed
  can leave the job flagged failing until its next ok run.

## Metrics and health

Set `hub.metrics_token` (from `${VAR}` or `metrics_token_file`, or the env
`HORTIX_HUB_METRICS_TOKEN`) to serve two endpoints on the web port, both
needing `Authorization: Bearer <token>`. Without a token both answer 404. The
token is read per request, so a reload rotates it.

- `GET /metrics`: Prometheus text format: `hortix_build_info`,
  `hortix_agent_up`, `hortix_job_health` (labelled `health`),
  `hortix_job_last_run_timestamp_seconds`,
  `hortix_job_last_success_timestamp_seconds`,
  `hortix_target_latest_size_bytes`, `hortix_notifications` (by `status`).
- `GET /health`: JSON
  `{"status":"ok"|"degraded","agents_offline":n,"jobs":{"ok":n,"warning":n,"failed":n,"unknown":n},"notifications_failed":n}`;
  `503` when a job is failing, an agent has been offline for more than
  5 min, or a notification delivery failed in the last 24 h; `200` otherwise.

A Prometheus scrape config, with the token in a file:

```yaml
scrape_configs:
  - job_name: hortix
    metrics_path: /metrics
    scheme: https                  # or http on a LAN
    authorization:
      type: Bearer
      credentials_file: /etc/prometheus/hortix_metrics_token
    static_configs:
      - targets: ["hortix.example.com:443"]
```
