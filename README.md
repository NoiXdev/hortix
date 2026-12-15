<p align="center">
  <img src="brand/logo/hortix-lockup.svg" alt="Hortix" width="360">
</p>

# Hortix

Hortix backs up your Docker workloads, driven by labels on your containers.
Label a container, and Hortix takes care of consistent, encrypted backups of
its databases, volumes and paths, and ships them to storage you control.

- **Label-driven**: describe what to back up next to the container itself.
- **Encrypted by default**: every archive is encrypted before it leaves the host.
- **Restorable**: backups are verifiable and can be restored on demand.

## Release candidate

Hortix is at release candidate `1.0.0-rc.1`. It works and is being tested, but
it may change between candidates. Do not yet make it the only copy of data you
cannot lose.

## What it does

- **Label-driven backups** of Docker workloads: databases (MySQL/MariaDB and
  PostgreSQL), volumes and paths, with optional hooks and stopping the
  container for a consistent copy. One encrypted archive per job.
- **Hub and agents**: a central hub with an agent on each Docker host, an
  all-in-one mode for a single server, and a standalone agent mode without a hub.
- **Encryption keys per host**: besides the hub's keys, archives of a host can be
  encrypted to keys of its own (for example one per customer), set on the
  host's page or in the config file (`encryption.agents`).
- **Policies** with cron schedules and grandfather-father-son retention,
  **storage targets** (S3-compatible and SFTP) and credentials. Define them in
  a config file (read-only in the web interface) or in the web interface.
- **Web interface** in English and German, with dark and light appearance:
  overview, hosts, jobs and runs, targets, policies, credentials,
  notifications, users and roles, audit log and the hub's encryption key.
- **Notifications** by e-mail and webhook for failed, missed and recovered
  backups and for offline agents.
- **Restore** from the web interface: pick an archive, restore all or part of
  it, onto the same or another host, with a safety backup taken first. Archives
  can also be inspected and restored from the command line.
- **Monitoring**: Prometheus metrics and a health endpoint.

## Quick start

This runs Hortix on one Docker host (all-in-one mode: the hub and an agent for
this host in one container) and backs up one container. You need Docker with
Compose and an S3-compatible bucket with an access key (Amazon S3, MinIO,
Backblaze B2, ...).

1. Create a directory with a `.env` file holding the key that seals what the
   hub stores: S3 and SFTP logins, the hub's own private encryption key, the key of its
   internal certificate authority, notification-channel secrets, database
   credential passwords and two-factor secrets. Keep a copy somewhere safe: without it the hub can no
   longer open any of these. Your archives stay readable only with the hub
   private key from step 5 (or your own age key), so keep that as well.

   ```sh
   mkdir hortix && cd hortix
   echo "HORTIX_SECRET_KEY=$(openssl rand -hex 32)" > .env
   ```

2. Save this as `compose.yaml` in the same directory:

   ```yaml
   services:
     hortix:
       image: ${HORTIX_IMAGE:-noixdev/hortix:1.0.0-rc.1}
       command: all-in-one
       restart: unless-stopped
       stop_grace_period: 2m
       ports:
         - "8080:8080"
       environment:
         HORTIX_SECRET_KEY: ${HORTIX_SECRET_KEY}
       volumes:
         - /var/run/docker.sock:/var/run/docker.sock
         - hortix-data:/var/lib/hortix

   volumes:
     hortix-data:
   ```

   The Docker socket gives Hortix access to your containers. It is effectively
   root on the host, so restrict who can reach the web interface and put it
   behind a reverse proxy for TLS.

3. Start it and read the setup token from the log:

   ```sh
   docker compose up -d
   docker compose logs hortix | grep setup_token
   ```

4. Open `http://<host>:8080`. The setup page asks for the token and creates
   the first admin account. Sign in with it.

5. Open **Encryption key** and choose **Show hub private key**. Store it
   offline, for example in a password manager: it is shown once. If the hub is
   lost, this copy (or an age key of your own) is the only way to restore the
   archives.

6. Open **Targets**, create an S3 target (endpoint, region, bucket, access key,
   secret key), then open **Policies** and create a policy with a schedule such
   as `0 3 * * *`, that target and a retention. The first policy you create
   becomes the default policy automatically.
   For a self-hosted S3 such as MinIO, enter its address as the endpoint and
   turn on path-style addressing (and, without TLS, plain HTTP). Leave the
   endpoint empty for Amazon S3.

7. Label a container. In its Compose file:

   ```yaml
   services:
     app:
       image: my-app
       labels:
         hortix.job: my-app
         hortix.volumes: uploads
   ```

   `hortix.volumes` names the volumes to back up. Other labels cover databases
   (`hortix.db`), paths (`hortix.paths`), hooks and stopping the container
   (`hortix.stop`). Recreate the container with `docker compose up -d`.

8. After a minute (the host rescans containers every minute) the job appears
   under **Overview**. Open it and choose **Run now**. When the run is `OK`,
   the archive is in your bucket.

Everything the web interface manages can also be declared in a config file. See
the documentation for that, for hubs with several hosts, for restoring and for
the full label reference.

## Documentation and links

- Documentation: <https://docs.noix.dev/hortix/>
- Project page: <https://noix.dev/en/projects/hortix>

## Image

`noixdev/hortix` on Docker Hub (linux/amd64, linux/arm64). The release candidate is
`noixdev/hortix:1.0.0-rc.1`; the Compose files pin it.

## Contributing

Contributions are welcome; see [CONTRIBUTING.md](CONTRIBUTING.md) and our
[Code of Conduct](CODE_OF_CONDUCT.md). Please report security issues privately as
described in [SECURITY.md](SECURITY.md).

## License

MIT, see [LICENSE](LICENSE).
