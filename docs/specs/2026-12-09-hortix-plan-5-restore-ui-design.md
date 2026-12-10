# Hortix Plan 5: Restore from the Web UI (short design)

Approved by the owner 2026-12-09. Builds on the main spec
`docs/specs/2026-12-08-hortix-design.md` §6.3, §7 and §8, which stay authoritative.

## Intent

Restore a backup at the push of a button from the hub UI. Today restore works
only through the `hortix restore` CLI on the host itself.

## Goals

- **Wizard:** from the job page, "Restore" on an archive runs through
  Archive → Selection → Target host → Confirmation → Progress.
- **Manifest:** shown before selecting. The admin restores everything or
  individual entries: a database, a volume, a path. Postgres globals are
  restored only when explicitly selected.
- **Target:** the original host, or another host whose containers carry
  matching `hortix.job` labels. Entries are mapped by service and
  volume/path. Unmapped entries are shown and skipped. Hortix creates no
  containers.
- **Confirmation:** lists exactly what will be overwritten and which
  containers will be stopped.
- **Safety backup:** a "pre-restore" backup of the affected entries runs
  before anything is touched. It is kept outside normal retention for 7 days.
- **Progress and result:** shown live in the UI. Restores appear in the
  job's history. `restore_finished` / `restore_failed` notifications are
  emitted, and each restore is written to the audit log.
- **Key:** when the hub keeps its private key, restore needs no further
  input. When it doesn't, the wizard asks for the key file. The key is held
  in memory for that one restore only and is sent to the agent over the
  existing mTLS stream.

## Non-goals

- Automatic restore tests.
- Stack or disaster recovery that recreates containers.
- Restoring onto hosts without an agent.

## Anti-goals

- A restore that silently overwrites something the confirmation didn't list.
- A private key that outlives the restore it was given for: never stored,
  never logged.

## Constraints

- **Admin only;** viewers see restore history but can't start one.
- **One operation per job at a time:** a running job can't be restored, and
  a job being restored doesn't start a backup.
- **Removed hosts:** archives of a revoked or removed host stay restorable
  onto another host.
- **Archive list:** comes from the target listing, cross-checked with the
  hub's run history.

## Approaches

Only one sensible way: reuse the existing restore engine
(`internal/restore`: plan, preflight, restorer, safety-backup hook) on the
agent, driven by a new hub→agent restore command over the existing agent
stream. The agent reports progress and a result back over the same stream.
The hub never decrypts archives itself; the agent downloads and decrypts, as
in the CLI.

The alternatives were dropped because they contradict decided parts of the
spec:
- the hub restoring directly via Docker would need Docker access on every
  host;
- a separate restore channel would bypass the mTLS stream.

## Left to the builder

- Protocol message shapes.
- How the hub reads a manifest from the target. A partial download of the
  archive head is preferred if the format allows it; otherwise the agent
  fetches and reports it.
- How a restore is stored and listed (its own table or run rows of a
  restore kind).
- The pre-restore retention mechanism.
- Wizard layout.
