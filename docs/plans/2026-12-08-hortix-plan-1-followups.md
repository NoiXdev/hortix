# Hortix Plan 1 — follow-ups

Open items carried out of Plan 1 (agent core). Every item went through task
review and the final whole-branch review and was judged safe to defer. Items
fixed during Plan 1 are not listed here.

## First in the next plan

- **tmpfs mounts become a permanent nested-mount problem.** A `type: tmpfs` mount
  below a declared volume is reported as "not backed up; declare it". Under the
  problem rule, that job's backups then exit 1 and skip retention forever.
  Fix: ignore `Mount.Type == "tmpfs"` in `internal/discovery/nested.go` and
  `internal/backup/copy.go`.
- **A single-file path that matches `hortix.exclude` cannot be restored.** The
  backup stores an empty entry, and the helper fails with "unsafe path in archive"
  after the first write, which leaves the containers stopped.
  Fix: treat an empty stream as "nothing to write" when `Base(dest)` matches a
  `--keep` pattern, or flag the contradiction at discovery.
- **A missing restore destination is only detected in the helper.** By then the
  containers are already stopped. The preflight could check that each
  volume/path destination exists.

## Behaviour to revisit

- A failed restart after a backup discards the good archive (Task 9 ruling).
  Alternative: keep and upload the archive, skip retention, fail loudly.
- A single-file restore keeps the file's current owner. Directory restores chown
  to the archive's uid/gid.
- `RestoreGlobals` runs with `ON_ERROR_STOP=0`, and on another host it can
  overwrite the superuser password hash. A Describe warning exists; the user
  docs still need to cover it (Plan 5).
- Excluded hardlink targets leave orphan links, which can make a tree entry
  unrestorable.
- Exec cancellation does not kill the process inside the container (documented
  caveat).
- Helper containers carry no label, so a SIGKILL during a restore orphans them.
  Add a `hortix.helper` label and clean up on start.
- `NewS3` with an endpoint that includes a scheme (`https://…`) needs a clear hint.
- `archive list` does not validate `--job`, and one failing target aborts the
  whole listing.
- MySQL `PROCESSLIST` is deprecated in newer MySQL, and the KILL list can race.
  The 60s lock wait is the safety net.

## Hardening and test gaps

- CI: pin the Docker actions in the image job to a SHA before the first release.
- Lint findings under the `e2e` build tag (G204, context-as-argument ×2).
- `O_NOFOLLOW` in single-file mode guards only the last path component.
- Test files over ~400 lines: `backup/runner_test.go`, `extract/extract_test.go`,
  `archive/archive_test.go`, `restore/restorer_test.go`.
- Smaller test gaps:
  - label parser branches
  - fake engine edge cases
  - Postgres `_FILE` credentials
  - retention with identical timestamps and daily+weekly combinations
  - the jobrun local-remove warning
  - a cancel between stop and first entry that actually reaches `apply`
  - scratch left empty after a wrong confirmation
- Code tidying:
  - `usage()` takes the lock twice
  - duplicated `spoolPrefix` and local-file checks
  - `dumpGlobals` repeats the step logic
  - mixed styles for gosec suppressions
- The commit footers name the model that wrote each commit (some Sonnet, some
  Opus). Rewrite them only if a single attribution is wanted before merge.
