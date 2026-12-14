# Changelog

All notable changes to Hortix are documented here.

## [Unreleased]

### Added

- Label-driven backups of Docker workloads: databases, volumes and paths, with
  optional hooks and container stop, into one encrypted archive per job.
- Archive inspection and restore from the command line.
- A central hub with agents on each Docker host, an all-in-one mode and a
  standalone agent mode.
- Policies with schedules and grandfather-father-son retention, storage targets
  (S3-compatible and SFTP) and credentials, definable in the config file
  (read-only in the web interface) or in the web interface.
- Web interface: overview, hosts, jobs and runs, targets, policies, credentials,
  notifications, users and roles, audit log and the hub's encryption key, in
  English and German, with dark and light appearance.
- Email and webhook notifications for failed, missed and recovered backups and
  offline agents.
- Metrics and health endpoints for monitoring.
- Restore from the web interface: pick an archive, restore all or part of it,
  onto the same or another host, with a safety backup taken first.
- Repository skeleton, `hortix version` command, CI and container image.
