# Hortix — Design

- **Status:** draft, awaiting owner approval
- **Date:** 2026-12-08
- **Product:** Hortix, a NoiXdev product (repo currently `docker-backup-manager`)

## 1. Intent

Hortix backs up Docker workloads. Containers declare *what* to back up through
Docker labels (database dumps, named volumes, paths). Hortix gathers everything that
belongs to one backup job — across several containers — into **one archive per run**,
encrypts it, and ships it to S3 and/or an SFTP target. A small web UI with login
shows the status of all hosts and backups and restores a backup at the push of a button.

**Why:** the owner runs several Portainer-managed Docker hosts and needs a backup tool
that fits that setup: label-driven, one overview over all hosts, restore without
hand-work. It is also published as a public NoiXdev product (docs + website), so it has
to be easy for strangers to adopt: one container on one server must be enough to start.

## 2. Goals, non-goals, anti-goals

**Goals (v1)**

- Label-driven discovery of what to back up; adding a container to a backup is one or two labels.
- One backup job = containers sharing `hortix.job=<name>` on a host → one archive per run.
- Database dumps for MySQL/MariaDB and PostgreSQL; named volumes; paths inside containers.
- Targets: S3 (any S3-compatible endpoint) and SFTP over SSH. A job may write to several targets.
- Central hub with web UI + auth, agents on each Docker host; also an all-in-one mode for single servers.
- Schedules, retention, notifications and missed-backup detection.
- Restore at the push of a button: whole archive or selected parts, to the same or another host.
- Archives stay usable without Hortix (plain `tar.zst`, age-encrypted, manifest inside).

**Non-goals (v1)**

- Automatic restore tests (scheduled test restores into throwaway containers).
- Disaster recovery that recreates whole stacks on a new host (Hortix restores *data*, not compose stacks).
- Deduplication / incremental backups (each run is a full archive).
- MongoDB, Redis, other databases (planned right after v1).
- Multi-tenancy (one hub = one organisation).
- **Docker Swarm.** v1 supports standalone Docker engines only; agents detect Swarm mode and
  show a clear "not supported" notice. Swarm support (service labels, scale-to-0 instead of
  stop, multi-node jobs) goes to the backlog.
- Backing up the Docker images themselves or container configuration.

**Anti-goals** (failure even if it technically works)

- Hortix becomes a single point of failure: if the hub is down, scheduled backups stop, or
  archives can only be read with a running hub.
- Backup data flows through the hub (bottleneck, extra copy of sensitive data).
- Getting started needs more than one container and a handful of labels.
- Target or database credentials scattered as plain text across compose files by default.
- A silent failure: a job that didn't run or failed and nobody is told.

## 3. Approaches considered

| | Approach | Trade-off | Decision |
|---|---|---|---|
| A | **All Go (hub + agent in one binary/image), React SPA, SQLite default** | Single small image, all-in-one mode is trivial, reuses proven Pulsix patterns (enrollment, mTLS, gRPC stream). Diverges from the Laravel house style. | **Chosen** |
| B | Hub in Laravel, agent in Go | Faster CRUD UI in the house style, but two languages and images, PHP can't hold long-lived gRPC streams (agents would poll), all-in-one becomes awkward. | Rejected |
| C | Agent wraps restic/borg instead of own archive | Dedup + mature encryption for free, but no "one backup = one tar", and archives need the tool to read. | Rejected (conflicts with the one-archive requirement) |

Topology was decided separately: **central hub + agents from the start** (owner's choice),
over "one standalone instance per host" or "standalone now, hub later".

## 4. Architecture

```
          browser ──HTTPS──▶  ┌──────────── Hortix Hub ────────────┐
                              │ web UI (SPA) · REST API · auth     │
                              │ SQLite/Postgres · policy store     │
                              │ gRPC endpoint (mTLS)               │
                              └───────▲──────────────▲─────────────┘
                     outbound gRPC    │              │   (status, logs, sizes only)
                     stream (mTLS)    │              │
            ┌─────────────────────────┴───┐   ┌──────┴──────────────────────┐
            │ Hortix Agent · host A        │   │ Hortix Agent · host B        │
            │ docker.sock · local scheduler│   │ ...                          │
            │ cached policy · scratch vol  │   │                              │
            └──────────────┬──────────────┘   └──────────────────────────────┘
                           │ archive data (direct)
                           ▼
                 S3 bucket  /  SFTP-over-SSH host
```

- **One binary, one image** (`docker.io/noixdev/hortix`, multi-arch amd64/arm64), mode by
  subcommand: `hortix hub`, `hortix agent`, `hortix all-in-one` (hub with an embedded
  agent for the local host), plus CLI commands (`hortix restore`, `hortix archive inspect`, …).
- **Agents connect out** to the hub; hosts need no open ports and may sit behind NAT.
- **Data never passes the hub.** Agents upload directly to targets; the hub receives run
  status, sizes, durations, manifests and logs.
- **Agents keep working without the hub.** Each agent caches its effective policy
  (schedules, targets incl. credentials, retention) locally and runs schedules itself.
  Results are buffered and reported when the hub is reachable again.

### 4.1 Hub ↔ agent protocol (pattern reused from Pulsix)

Follow Pulsix `proto/pulsix/agent/v1/agent.proto` and `internal/agentenroll`, `internal/ca`:

1. Admin creates an **enrollment token** in the UI (single use, expiring); the UI shows a
   ready-to-paste compose snippet for the agent.
2. Agent calls `Enroll(token, CSR)` and receives a client certificate from the hub's
   internal CA; certificates are renewed via `Renew` before expiry.
3. Agent opens a long-lived bidirectional `AgentStream`:
   - hub → agent: policy updates, "run job now", restore commands, cancel.
   - agent → hub: heartbeat, discovered jobs (label inventory), run events/logs, run results, restore progress.
   Timestamps an agent sends (run and restore start/finish, restore progress) are checked
   before they are stored: an unset or invalid one (outside years 0001..9999) is replaced by
   the hub's own time, and a missing restore start keeps the stored one, so a misbehaving
   agent cannot make the restore list unrenderable. Restore times read back from the store
   are clamped to that range, so rows stored before this check still render
   (security fix, 2026-12-15).

**Token revocation (security fix, 2026-12-15).** A token may allow up to 1000 enrollments, so
revoking an agent alone did not stop its host from enrolling again with the token's remaining
uses. Each agent now records the token it claimed (`agents.enroll_token_id`, migration 00019),
and revoking the agent revokes that token in the same transaction. Admins see every token (uses,
expiry, state, the hosts it enrolled; never the secret) on the Agents page and can revoke one
there (`GET /agents/tokens`, `DELETE /agents/tokens/{id}`, audit `token.revoke`) or with
`hortix token list` / `hortix token revoke <id>`. Agents a revoked token already enrolled stay.

Code is copied/adapted from Pulsix, not imported (separate repos). Extracting a shared Go
module is out of scope for v1.

## 5. Configuration model

**Labels say *what*. The hub says *where*, *when*, and *how long*.**

### 5.1 Container labels

| Label | Meaning |
|---|---|
| `hortix.job` | Job name. All containers on a host with the same value form one job → one archive. Required. |
| `hortix.db` | `mysql` (also MariaDB) or `postgres`. Dump this container's database server. |
| `hortix.db.databases` | Optional comma list; default: all databases (excluding system schemas). |
| `hortix.db.user` / `hortix.db.user-env` | Optional user, or the env var holding it. |
| `hortix.db.password-env` | Optional env var (of this container) holding the password. |
| `hortix.db.credential` | Optional name of a credential stored in the hub (alternative to env). |
| `hortix.volumes` | Comma list of named volumes mounted in this container. |
| `hortix.paths` | Comma list of absolute paths inside this container. Each path must lie on a mount (bind mount or volume); a path in the container's own filesystem layer is reported as a label problem and skipped. |
| `hortix.stop` | `true` → stop this container while its volumes/paths are copied (DB dumps don't need it). |
| `hortix.pre` / `hortix.post` | Optional command run via `docker exec` in this container before/after the job. |
| `hortix.exclude` | Optional glob list excluded from volumes/paths. |

Example:

```yaml
services:
  shop-db:
    image: mariadb:11
    labels:
      hortix.job: shop
      hortix.db: mysql
  shop-app:
    image: shop:latest
    labels:
      hortix.job: shop
      hortix.volumes: uploads,config
      hortix.paths: /var/www/storage
      hortix.stop: "true"
```

**Credential resolution order** for databases: `hortix.db.credential` (hub-stored) →
explicit `*-env` labels → image conventions (`MYSQL_ROOT_PASSWORD`, `MARIADB_ROOT_PASSWORD`,
`MYSQL_USER`/`MYSQL_PASSWORD`, `POSTGRES_USER`/`POSTGRES_PASSWORD`, incl. `*_FILE` variants
read via `docker exec cat`). Plain-text passwords in labels are **not supported** (anti-goal).

**Credential release (2026-12-15).** Naming a hub credential in a label is not enough to get
it: an admin releases a credential per (agent, job) on the Credentials page. The hub sends a
credential to an agent only while one of the agent's present jobs names it and that job is
released (`credential_bindings`); the pushed spec lists the released jobs, and the agent
refuses the credential for any other job before it dumps or restores. A job that names an
unreleased credential shows as "waiting for approval" and its dump fails with a message that
says so. Migration 00016 released every reference that existed at upgrade time, so running
setups keep working. A standalone agent hands a config credential only to the jobs listed in
its `jobs:` (validated as `hortix.job` names); a credential without `jobs:` serves no job, and
the agent refuses an empty job list in every mode (security fix, 2026-12-15). A hub ignores a
config credential's `jobs:`; there the releases above apply.

### 5.2 Hub-side configuration

- **Targets:** S3 (endpoint, region, bucket, prefix, access key, secret, path-style flag) and
  SFTP over SSH (host, port, user, SSH private key, known-host fingerprint, remote path).
- **Policies:** schedule (cron expression), one or more targets, retention, notification
  routing. A **default policy** applies automatically to newly discovered jobs, so adding
  labels is enough to get backups; per-job overrides in the UI.
- **Retention:** GFS-style `keep-last`, `keep-daily`, `keep-weekly`, `keep-monthly`, applied
  **by the agent** per job and target after a successful upload. Agents therefore hold target
  credentials with delete rights (owner decision, 2026-12-08). Accepted risk: whoever takes
  over a host's Docker socket can delete that host's backups. The docs state this and
  recommend bucket versioning. Hub-side retention with write-only agent credentials and
  immutable targets (S3 Object Lock / lifecycle) are on the backlog (§15).
- **Host keys (2026-12-15):** by default every agent on a target gets the target's one shared
  login, so a compromised host can delete or overwrite the archives of **every** host on that
  target, not only its own. An admin can give an agent its own login per target
  (`target_agent_keys`; S3 access/secret key, or SFTP private key and optional user). The agent
  then gets that login in its policy and in restore messages instead of the shared one; the
  hub keeps the shared login for its own archive listing. To isolate hosts, give every agent
  on a shared target its own key limited to `<prefix>/<agent-id>/` (for example an S3 user
  policy or a chrooted SFTP user), plus read access to any other host's prefix it may restore
  from. Agents without a host key, including newly enrolled ones, still get the shared login.
  Bucket versioning or Object Lock remain recommended.
- **Encryption key** (see §6.3).
- **Notifications:** SMTP e-mail and generic webhook (JSON). Events: run failed, run
  succeeded after failure, missed run, agent offline, restore finished/failed.
- **Limits against a misbehaving agent (2026-12-15):** the hub refuses an inventory with more
  than 500 jobs, an invalid job name, or one that would bring the agent past 2000 stored jobs,
  and stores nothing of it. Job alerts go out only for present jobs of active agents. The
  outbox is sent round-robin per agent, so one agent's alerts cannot hold back another's, and
  revoking an agent ends its pending notifications as failed ("agent revoked").
- All secrets are stored encrypted at rest with a master key from `HORTIX_SECRET_KEY`.
  Secrets are pushed to agents only over the mTLS stream and cached on the agent encrypted
  with a key derived from its client certificate's private key.

Jobs are scoped per host: `hostA/shop` and `hostB/shop` are different jobs.

### 5.3 Identity (builder-check call)

- **Host** = the agent's stable ID (UUID assigned at enrollment) plus a display name. The
  ID is used in storage paths and the manifest, so renaming a host breaks nothing.
- **Container** = compose service name (`com.docker.compose.service`) within the compose
  project (`com.docker.compose.project`); for containers without compose, the container
  name. Scaled services: volumes/paths are taken from replica 1 only, DB dumps from one
  replica; the UI warns when a labeled service has more than one replica.
- **Volume** = the name as written in `hortix.volumes` is matched against the container's
  mounts by compose-declared name first, then by real Docker volume name. The manifest
  stores both the real volume name and the mount destination; restore maps by
  (service, mount destination).
- **Storage layout:** `<prefix>/<agent-id>/<job>/<job>-<UTC timestamp>.tar.zst.age`.

### 5.4 Configuration as code (owner requirement, 2026-12-08)

Hub and agent must be fully configurable without the UI, so tools like Ansible can roll out
targets and policies that apply by default — a new host needs no clicking.

- **Config file** (YAML, path from `HORTIX_CONFIG`, default `/etc/hortix/hortix.yml`) declares:
  `targets` (S3/SFTP), `policies` (schedule, targets, retention, notifications; exactly one may
  be `default: true`), `notifications`, `encryption.recipients`, `users` (bootstrap admin), and
  hub/agent settings (listen addresses, data dir, hub URL, enrollment token).
- **Env vars:** every scalar setting is also settable as `HORTIX_<PATH>` (e.g.
  `HORTIX_HUB_URL`); env wins over the file.
- **Secrets never inline:** secret fields accept `${ENV_VAR}` expansion or a `*_file` variant
  pointing at a file (Docker/Ansible secrets).
- **Applied on start and on reload** (SIGHUP and `POST /api/config/reload`): provisioned
  resources are created/updated by their stable `id` from the file; renaming in the file
  keeps the id.
- **Managed resources are read-only in the UI** (owner decision): a target or policy whose `id`
  comes from the file is shown as "managed by config" and cannot be edited, renamed or deleted
  in the UI or API (the API answers 409 with a pointer to the file). The file is the single
  source of truth, so a config run never overwrites hand edits. Duplicating a managed resource
  is allowed and yields a normal, UI-owned copy; UI-owned resources keep full CRUD (§8).
- **Removal from the file** (builder's call): on reload a managed resource that is no longer in
  the file is deleted if nothing references it; if it is still referenced it stays, read-only,
  flagged "removed from config, still in use", and the reload reports a warning.
- **Standalone agent:** an agent started with a config file and no hub URL runs the declared
  default policy and targets locally (same file format), so Ansible-only fleets work without a hub.
- `hortix config validate <file>` checks a file offline (schema, references, secrets resolvable).

## 6. Backup run

1. Scheduler (on the agent) fires, or the hub sends "run now".
2. Agent resolves the job's containers from current labels.
3. `pre` hooks run.
4. **Database dumps** via `docker exec` in the DB container using its own client tools
   streamed out of the exec into the staging area. No DB clients in the Hortix image.
   Always **one dump per database** (so single databases can be restored):
   MySQL/MariaDB `mysqldump --single-transaction --routines --events --triggers <db>`;
   Postgres `pg_dump -Fc <db>` per database plus `pg_dumpall --globals-only` (roles).
5. **Volumes and paths** via the Docker archive API (`GET /containers/{id}/archive?path=…`)
   on the labeled container (volumes resolved to their mount point in that container).
   If `hortix.stop=true`, the container is stopped before and restarted after its copy.
6. `post` hooks run (also on failure, with the failure status in env).
7. Archive is assembled, compressed, encrypted, uploaded to every target, then retention runs per target.
8. Result (status per step, sizes, duration, manifest, log) is reported to the hub.

A job never runs twice concurrently on the same host; the run is skipped and reported.

### 6.1 Archive format

`<job>-<UTC timestamp>.tar.zst.age` (stored under `<agent-id>/<job>/`, see §5.3), decrypted and decompressed a plain tar:

```
manifest.json                 # format version, hortix version, agent id + name, job, timestamp, entries, checksums
db/<service>/<database>.sql   # MySQL/MariaDB
db/<service>/<database>.dump  # Postgres custom format
db/<service>/_globals.sql     # Postgres roles
volumes/<service>/<volume>/...
paths/<service>/<escaped-path>/...
```

The manifest carries a `format` version; the format is public and changes only additively.

The manifest lists every entry with its source container, image, type and SHA-256. The
format is documented publicly so archives can be restored by hand (`age -d | zstd -d | tar x`).

**Reader bounds (security fix, 2026-12-15).** Hortix never writes GNU sparse members (old
`S` type or PAX `GNU.sparse.*` records), so every reader refuses them: manifest read,
verify, extract and the helper's `extract` step. A sparse member would read as far more
bytes than the archive holds and slip past the manifest's size check. Extract also stops an
entry as soon as it delivers more bytes than its manifest `size`, instead of noticing the
mismatch after writing. The zstd decoder accepts windows up to 64 MiB (the writer uses
zstd's default level, an 8 MiB window); a frame asking for more is refused.

### 6.2 Staging

The agent builds the archive in a scratch volume (`/var/lib/hortix/scratch`) and uploads the
finished file. Required free space ≈ compressed archive size; the agent checks free space
before the run and fails early with a clear message. Streaming straight to S3 multipart is a
later optimisation.

### 6.3 Encryption

- Archives are encrypted with **age** (X25519 recipients). Encryption is on by default.
- On first start the hub generates a key pair. The UI shows the private key **once** with a
  strong prompt to store it safely (download as file).
- The hub keeps the public recipient(s) and pushes them to agents. Additional recipients
  (e.g. an offline key) can be added.
- **Private key storage:** by default the hub also stores the private key, encrypted with
  `HORTIX_SECRET_KEY`, so restore works at the push of a button. Setting "don't keep the
  private key" makes the UI ask for the key at every restore; it is then held in memory only
  for that restore.
- **No private key leaves the hub (security fix, 2026-12-15).** The hub key, or an uploaded
  copy of it, opens every host's archives, so a restoring agent never gets it. For a restore
  the hub reads only the archive's age header from the target (bounded to 64 KiB), unwraps the
  archive's 16-byte file key in memory and sends that (`RestorePlan.file_key`,
  `RestoreRun.file_key`; the old `identity` field is reserved). The agent opens the archive with
  an identity that answers every header with that file key; age's header MAC makes it open
  that one archive only. A key that does not open the archive is refused at the hub (422 on
  `key`), an archive missing on the target is a 422 on `archive_key`, and an unreadable target
  a 409. Rotating the hub key stays a backlog item.

## 7. Restore

- UI: pick host → job → archive (from target listing, cross-checked with the hub's run
  history) → see the manifest → select all or individual entries (a database, a volume, a path).
- **Target:** the original containers, or another host with an agent whose containers carry
  matching `hortix.job` labels. Entries are mapped by container service name and volume/path
  name; unmapped entries are shown and can be skipped. Hortix does not create containers.
- **Confirmation dialog** lists exactly what will be overwritten and which containers will be stopped.
- **Safety backup:** before restoring, the agent runs a backup of the affected entries
  ("pre-restore" run, kept outside normal retention for 7 days).
- **Order:** stop all non-DB containers of the job (DB containers keep running) →
  for each volume/path: run a short-lived helper container (the Hortix image) with
  `--volumes-from` the stopped container, empty the mount destination and extract the
  entry → import DB dumps via `docker exec` → start the stopped containers → report.
  App containers stay stopped until the DB import has finished.
- **Database semantics:** restoring a database **drops and recreates** it, then imports the
  dump (MySQL: `DROP DATABASE`/`CREATE DATABASE` + `mysql`; Postgres: `pg_restore --clean
  --create`). Postgres roles (`_globals.sql`) are only restored when explicitly selected;
  on another host, the target container's own credentials are used for the import.
- **CLI:** `hortix restore <archive> --key <file>` works on a host with only the Docker socket
  and the archive (no hub), for the hub-is-gone case.
- **Builder calls (Plan 5, restore from the UI):** a restore is a hub record in its own
  `restores` table (`planning → planned | plan_failed`, then `running → finished | failed |
  interrupted`), not a run row. The target agent plans and runs it over the existing agent
  stream; the hub never decrypts an archive. Manifests come from the run history, then from
  earlier safety backups, else the agent reads the archive (a head read is impossible: the
  manifest is the last tar member, behind age and zstd), which needs the key. The target host
  must have the same job name (`--from-job` stays CLI-only). The safety backup covers the
  whole job, a superset of the affected entries, as in the CLI. Pre-restore retention is
  unchanged: outside GFS, deleted after 7 days by the job's next normal run. A started
  restore cannot be cancelled in v1. Details: `docs/specs/2026-12-09-hortix-plan-5-restore-ui-design.md`,
  `docs/plans/2026-12-09-hortix-plan-5-restore-ui.md`.
- **Archive provenance (security fix, 2026-12-15):** a storage target's login is shared by the
  hosts that use it (or held by someone else with access to the bucket), so an object below
  `<agent-id>/<job>/` proves nothing about who wrote it. The agent therefore reports the
  hex SHA-256 of every encrypted archive it uploads (`RunResult.archive_sha256`, and
  `RestoreResult.safety_archive_sha256` for safety backups; stored in `restores.safety_archive_sha256`).
  The archive listing marks an archive **verified** only when the job's own agent reported it:
  a backup run that uploaded that name to that target, or a restore's safety backup. A restore
  result keeps its safety archive (key, manifest, digest) only when the key is a pre-restore
  archive of that restore's own agent and job (`<agent-id>/<job>/pre-restore/<job>-<time>.tar.zst.age`);
  any other key is dropped, and a safety manifest is looked up only among restores of the
  archive's own agent and job, so one agent cannot attach a manifest to another agent's archive
  (security fix, 2026-12-15). Planning a
  restore of an unverified archive is refused (422 on `archive_key`) unless the admin sets
  `allow_unverified` (the UI asks for an explicit checkbox; the hub logs a warning); this keeps
  disaster recovery after a lost hub database possible. The hub sends the recorded digest and
  the source agent in `RestoreSource`; the agent hashes the downloaded file before it decrypts
  anything and refuses a mismatch, and it refuses a manifest whose `agent_id` is not the source
  agent. Runs reported before agents sent digests are checked by record only.

## 8. Hub web UI

Pages (v1):

- **Overview:** all hosts and jobs, last run status, age of the last good backup, next run,
  total size per target, missed/failing jobs on top.
- **Host detail:** agent status/version, discovered jobs with their containers and labels,
  label problems (e.g. `hortix.db` set but no credentials found).
- **Job detail:** policy (schedule, targets, retention), run history with logs and sizes,
  archives per target, "run now", "restore".
- **Restore wizard** (§7), **Targets**, **Policies**, **Notifications**, **Agents** (enroll, revoke),
  **Users**, **Encryption key**, **Audit log**.
- **Targets and policies have full management:** create, edit, rename, duplicate, delete.
  Delete is refused while a job or policy still references the item (the UI lists them).
  References use stable ids, so a rename changes nothing for jobs. Config-managed items
  follow §5.4.

**Auth:** local users (argon2id), session cookie, optional TOTP. Roles: `admin` (everything)
and `viewer` (read-only). The first admin is created at first start (setup screen). OIDC is a later addition.

**Languages:** English and German from the start (SPA and notification texts), English as
fallback, following the Pulsix locale approach.

**Status colours** are separate from the brand gold: ok = green, warning = orange, failed = red,
unknown = grey. Gold is never used as a status colour.

## 9. Monitoring

- The hub computes the expected next run per job; if no result arrives within a grace window
  (default 30 min after the expected time), the job is marked **missed** and a notification fires.
- Agent offline > 5 min → notification.
- A small `/metrics` (Prometheus) endpoint on the hub and a JSON status endpoint, so Pulsix or
  any monitor can check Hortix. Deeper Pulsix integration is a later topic.

## 10. Deployment

All-in-one (single server):

```yaml
services:
  hortix:
    image: noixdev/hortix:latest
    command: all-in-one
    ports: ["8080:8080"]
    environment:
      HORTIX_SECRET_KEY: ${HORTIX_SECRET_KEY}
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - hortix-data:/var/lib/hortix
```

Agent on additional hosts: `command: agent`, `HORTIX_HUB_URL`, `HORTIX_ENROLL_TOKEN`, docker socket, data volume.
The hub runs behind the user's reverse proxy for TLS on the web UI; the gRPC endpoint uses
its own internal CA (separate port, default 8443). Deployment of the owner's instances is via Portainer.

The gRPC port is reachable without credentials, because enrollment needs no client
certificate. A connection without a client certificate is bounded (2026-12-15): the hub reads
at most 64 KiB from it and closes it 30 s after the handshake; every TLS handshake must finish
in 10 s, and a connection carries at most 16 concurrent streams. Only a peer with an agent
certificate may send messages up to 16 MiB. The hub does not cap the number of connections;
put a per-IP connection limit in front of the gRPC port (firewall or TCP proxy) if it is
reachable from the internet.

The docker socket is effectively root on the host; docs say so plainly and recommend
restricting who can reach the hub UI. (A socket proxy is not usable because exec and archive
endpoints are required.)

## 11. Brand

Decided in brainstorming: mark **C1 "archive box, lid lifted"** — box in `#F2F4F8` on ink
`#0E1117`, lid in gold **`#FFB020`**; on light backgrounds box `#0E1117`, lid `#C98400`.
Wordmark "hortix", JetBrains Mono ExtraBold, tracking −0.045em, final `x` in gold, outlined to paths.
Mark geometry (64×64): body `M14 28 V49 Q14 55 20 55 H44 Q50 55 50 49 V28` + handle
`M26 38 H38` (stroke 5, round), lid `rect x9 y12 w46 h10 rx3` rotated −9° around (12,20) (stroke 5).
Asset set mirrors `pulsix/brand/` (mark dark/light/mono, wordmark, lockups, banner, app icon,
avatar, favicon set, PNG exports, `tokens.css`/`tokens.json`, `README.md`, generator script).
UI type: JetBrains Mono for IDs/values, Inter for copy.

## 12. Repository, docs, website

- Repo: `hortix` (rename from `docker-backup-manager`), MIT licence, layout and conventions
  following Pulsix (`cmd/`, `internal/<domain>`, `proto/`, `web/`, `brand/`, `deploy/`,
  `docs/specs`, `docs/plans`), Conventional Commits with CI gate.
- Testing: TDD; unit tests with fakes; integration tests with containers (MariaDB, Postgres,
  MinIO, an SFTP server container, a real Docker daemon); SPA with Vitest; a few Playwright E2E flows.
- User docs in `noix-docs` under `src/content/docs/hortix/` (getting started, label reference,
  targets, restore, manual restore without Hortix, security notes).
- Website entry on noix.dev (`src/content/projects/{de,en}/hortix.md`). Public copy contains
  no implementation stack details (no language/framework names).

## 13. Milestones (suggested)

1. **Brand + skeleton:** brand assets, repo layout, CI, image build.
2. **Agent core (CLI-usable):** label discovery, MySQL/Postgres dumps, volumes, paths, stop/hooks,
   archive + age, S3 target, `hortix backup`/`restore`/`archive inspect` CLI.
3. **Hub:** auth + setup, SQLite store, CA + enrollment + stream, inventory and run reporting,
   overview/host/job pages, policies + default policy, agent-side scheduler with cached policy, all-in-one mode.
4. **Operations:** SFTP target, retention, notifications, missed-run detection, metrics.
5. **Restore in UI:** wizard, partial restore, cross-host mapping, pre-restore safety backup.
6. **Release:** docs, website entry, v1.0 image.

## 14. Left to the builder

- Go module layout details, library choices (Docker SDK, AWS SDK v2, age, zstd, cron parser, SPA stack within React).
- DB schema, REST API shape, proto message details.
- Exact log/event formats, UI component design within the brand rules.
- Postgres support for the hub can ship in v1 or later, as long as SQLite is the default.
- Cron timezone handling, status of a run that succeeded on one target and failed on
  another, how the hub lists archives, how jobs discovered while the hub is offline get the
  default policy (the agent caches the default policy too).

## 15. Backlog (after v1)

- Docker Swarm support.
- Ransomware-resistant targets: hub-side retention with write-only agent credentials;
  S3 Object Lock / lifecycle-managed targets.
- MongoDB, Redis.
- Automatic restore tests; stack-level disaster recovery.
- OIDC login; deeper Pulsix integration.
- Streaming uploads (S3 multipart) without local staging.
- Rotating the hub's age key (new recipient for new archives; old key kept for old ones).

## 16. Decision log

| Decision | By |
|---|---|
| Name Hortix; logo C1 archive box, gold `#FFB020` | owner |
| Own hosts + public NoiXdev product with docs and website | owner |
| Central hub + agents from the start | owner |
| Labels = what; hub = where/when/how long | owner |
| Restore at the push of a button (no auto-restore tests / DR in v1) | owner |
| All Go + React SPA (approach A) | owner |
| No Swarm in v1, backlog | owner |
| Agent-side retention (no immutable targets in v1) | owner |
| `hortix.stop` stays opt-in; by default no container is stopped during a backup | owner |
| Targets/policies: full CRUD incl. rename in the UI | owner |
| Hub and agent fully configurable via config file/env (Ansible), standalone agent mode | owner |
| Config-managed resources in the UI | **read-only** ("managed by config"); duplicate yields an editable UI-owned copy |
| Agent connects out, mTLS + gRPC stream, Pulsix pattern | Claude |
| Data goes agent → target directly; agent schedules locally with cached policy | Claude |
| Dumps via `docker exec` in the DB container; one dump per database | Claude |
| Archive `tar.zst` + age, private key stored encrypted in hub by default (opt-out) | Claude |
| Pre-restore safety backup; restore drops and recreates databases | Claude |
| Paths only on mounts; identity by compose service + agent ID | Claude |
| Local users + TOTP, roles admin/viewer; UI in de + en | Claude |
| Notifications SMTP + webhook; SQLite default | Claude |
| Repo rename to `hortix`, image `noixdev/hortix`, MIT | Claude |
| Second target type: SFTP instead of rsync. Archives are whole encrypted files, so rsync's delta transfer brings nothing; SFTP keeps the single static binary (no `rsync`/`ssh` in the image); the remote host needs only SSH with the SFTP subsystem | Claude |
| Restore from the UI: own `restores` table; the target agent plans and restores over the agent stream; the hub never decrypts | Claude |
| Restore manifests from run history, then safety backups, else the agent reads the archive with the key (no head read: the manifest is the last tar member) | Claude |
| Restore onto another host needs the same job name; `--from-job` stays CLI-only. No cancel of a started restore in v1 | Claude |
| Safety backup covers the whole job (superset, as in the CLI); pre-restore archives deleted after 7 days by the job's next normal run | Claude |
| A restore still planning whose host reconnects without it ends `plan_failed` ("nothing was changed"), not `interrupted`: a plan changes nothing | Claude |
| Only restores created (planning) or started (running) before the agent's current connection may be marked lost on reconnect, so a restore sent right after a reconnect is not judged by the earlier snapshot | Claude |
| Agent shutdown mid-restore: cancel at once before any container is stopped, otherwise let the restore run up to 90 s more, so an agent update does not leave a nearly finished restore half-written | Claude |
| A safety backup's link opens the wizard on the target host and finds its storage target from the archive listing (it lands on the target host's policy targets, not the source's) | Claude |
| "Include database roles" with chosen entries replays only the roles of services whose database is chosen, so roles never land in an unrelated database server (where they could overwrite role passwords) | Claude |
| A refused restore start (409) shows as a banner next to the start button, keeping the hub's reason visible | Claude |
| A started restore runs only the plan the admin confirmed: `RestoreRun` carries the plan lines, and the agent fails with "the host changed since the plan; plan again; nothing was changed" before any change when its plan at start reads differently (an older hub sends none: no check). Plans do not expire; this check covers an old plan | Claude |
| Revoking an agent ends its active restores at once (running → `interrupted`, notified; planning → `plan_failed`), as the agent will never report on them | Claude |
| The agent's result is the truth: a restore marked `interrupted` that later gets its result moves to `finished` or `failed`, notified under its own dedupe key `restore:<id>:result` | Claude |
