# Backup, restore and migration

This page is the practical guide: what to copy, how to get it back, and how to
move Waywatch. The details of upgrades, migrations and the secret key are in
[Upgrading, backups and restore](upgrading.md).

## What to back up

Everything Waywatch keeps is in its data directory (`/data` in the container,
set with `WAYWATCH_DATA_DIR` or `--data-dir`; see
[configuration](configuration.md)):

| Item | Where | In a Waywatch backup? | Needed to restore? |
|---|---|---|---|
| Database: plays, statistics, accounts, servers, rules, notification channels, settings | `<data-dir>/waywatch.db` (plus `-wal` and `-shm` while running) | Yes | Yes |
| Secret key | `<data-dir>/secret.key`, or the `WAYWATCH_SECRET_KEY` variable | **No** | Yes, to read stored credentials |
| Backups | `<data-dir>/backups/` | n/a | No |
| Unfinished import uploads | `<data-dir>/imports/` | No | No |
| Your deployment: `compose.yml`, environment variables, reverse proxy configuration | Wherever you keep them | No | Yes, to run it the same way |

Credentials (media server API keys, notification and integration secrets) are
stored encrypted with the secret key. A backup without the key restores
history, statistics, accounts and settings, but every encrypted credential has
to be entered again. Keep the key in a different place from the backups, for
example a password manager.

### What Waywatch backs up for you

The `internal/backup` package writes a copy of the database with SQLite's
`VACUUM INTO`, which is consistent while Waywatch is running, then opens the
copy and runs `PRAGMA integrity_check` before reporting it as good. Files are
named `waywatch-YYYYMMDD-HHMMSS-auto.db` or `-manual.db` (UTC), with `.age` at
the end when encrypted, and live in
`<data-dir>/backups/`.

- Automatic: every 24 hours of uptime; the 7 newest automatic backups are
  kept.
- Manual: **Settings → Backups → Create backup**, or `POST /api/v1/backups`.
  Never deleted automatically.
- Download or delete: **Settings → Backups**, or `GET` / `DELETE
  /api/v1/backups/{name}`.
- All of these need the `settings.manage` permission.

The automatic backups sit on the same disk as the database, so they do not
protect against losing the disk. Let Waywatch [copy them to S3
storage](#a-copy-in-s3-storage), or copy them off the machine yourself
(download from **Settings → Backups**, or copy files out of
`<data-dir>/backups/`).

Copying `waywatch.db` directly while Waywatch runs is not safe; use a backup
file, or stop Waywatch first.

### Encrypted backups

A backup holds everything in the database, including names, addresses and
watch history. Set `WAYWATCH_BACKUP_PASSPHRASE` and restart Waywatch to encrypt
every new backup:

```sh
openssl rand -base64 32   # makes a good passphrase
```

- Encrypted files end in `.db.age` and use the open
  [age](https://age-encryption.org) format. `waywatch restore` opens them when
  the same variable is set; `age --decrypt -o waywatch.db <file>` does too.
- **Without the passphrase nobody can open them, you included.** Keep it where
  you keep the secret key, not next to the backups.
- Existing backups are not changed. After a new passphrase, older files still
  need the old one.
- The database itself is not encrypted, and while a backup is being made there
  is an unencrypted copy in `<data-dir>/backups/` for a moment.

### A copy in S3 storage

With these variables Waywatch copies every new backup, automatic and manual, to
storage that speaks the S3 protocol (Amazon S3, Backblaze B2, Cloudflare R2,
Wasabi, MinIO):

```yaml
environment:
  WAYWATCH_BACKUP_S3_URL: https://s3.eu-central-1.amazonaws.com/my-bucket/waywatch
  WAYWATCH_BACKUP_S3_REGION: eu-central-1
  WAYWATCH_BACKUP_S3_ACCESS_KEY: ...
  WAYWATCH_BACKUP_S3_SECRET_KEY: ...
  WAYWATCH_BACKUP_PASSPHRASE: ...   # recommended: encrypts the copies
```

- The address is the endpoint, the bucket and, if you like, a folder. The bucket
  must exist. Names may have letters, digits and `. _ ~ -`.
- The key needs permission to write and delete objects in that folder
  (`s3:PutObject`, `s3:DeleteObject`). It never reads or lists anything.
- When Waywatch deletes an old automatic backup, it deletes its copy as well,
  after the new copy has arrived. Backups you delete by hand keep their copy.
- A failed copy is tried three times, then logged and shown under **Settings →
  Backups**. The backup on the server is kept either way.
- One backup can be at most 5 GB.
- To restore, download the file from the storage and use it as below.

The signing was checked against Amazon's published example and a local test
server, not yet against a real storage provider.

## Restore

`waywatch restore` replaces the database with a backup. The command and its
only flag are:

```text
waywatch restore <backup-file> [--data-dir DIR]
```

Flags come after the file name. `--data-dir` can be left out when
`WAYWATCH_DATA_DIR` is set (or the default directory is right).

1. Stop Waywatch. The command does not check whether it is running.
2. Run the restore. An encrypted backup (`.db.age`) also needs
   `WAYWATCH_BACKUP_PASSPHRASE`. The backup is verified first (integrity check and a
   schema check); a file that fails is refused and nothing is changed.
3. The current database is moved aside as
   `waywatch.db.pre-restore-<UTC time>` (with its `-wal` and `-shm` files),
   the backup is copied into place, and the command prints where the old
   database went.
4. Make sure the same secret key is in place, then start Waywatch.

Docker Compose:

```sh
docker compose stop waywatch
docker compose run --rm waywatch restore /data/backups/waywatch-20261201-030000-auto.db
docker compose start waywatch
```

Binary:

```sh
waywatch restore ./waywatch-20261201-030000-auto.db --data-dir /var/lib/waywatch
```

At start-up Waywatch applies any migrations the backup lacks, so a backup from
an older version can be restored into a newer one. Once you have confirmed
everything is right, delete the `waywatch.db.pre-restore-*` files.

## Moving to a new host or container

1. On the old host, create a manual backup and download it (or copy it out of
   `<data-dir>/backups/`). Copy `secret.key` as well, or note your
   `WAYWATCH_SECRET_KEY`.
2. Install Waywatch on the new host at the same version as the old one if you
   can ([installation](installation.md)), but do not start it. For
   bind-mounted data in Docker, the directory must be owned by UID 65532.
3. Put `secret.key` into the new data directory (mode `0600`), or set the same
   `WAYWATCH_SECRET_KEY`. If both exist, the variable wins.
4. Put the backup file where the new Waywatch can read it and run
   `waywatch restore` as above. On a fresh data directory there is no old
   database, so no `pre-restore` copy is made.
5. Start Waywatch and check the log for `waywatch started`.
6. Open **Servers**: each media server should come online. Waywatch connects
   from the new host, so the media servers must be reachable from it (see the
   [outbound request guard](installation.md#private-networks-and-the-outbound-request-guard)).
7. Update anything that points at the old host: the reverse proxy, DNS,
   `WAYWATCH_BASE_URL`, [monitoring agents](agent.md) (their configured server
   address), Prometheus scrape targets and links in notification templates.
8. Stop the old instance only after the new one has been checked, so two
   copies do not poll the same media servers.

Moving to a different media server host does not need a restore: edit the
server's address under **Servers** instead.

## Changing the base URL or reverse proxy

Nothing is stored in the database that depends on the address, so this is a
configuration change:

- Set `WAYWATCH_BASE_URL` (or `--base-url`) to the address people open, for
  example `https://waywatch.example.com`. An `https://` value turns on Secure
  cookies and is trusted for cross-origin request protection. Without it, a
  sign-in through a new address can fail with *Cross-origin request detected*.
- Set `WAYWATCH_TRUSTED_PROXIES` to the proxy's address or network so client
  addresses and HTTPS detection use the forwarded headers.
- Restart Waywatch, then sign in again (the cookie is tied to the address).
- The proxy must pass live updates and the `Host` header; see
  [reverse proxy](reverse-proxy.md) and
  [troubleshooting](troubleshooting.md#signing-in).
- Re-enroll or edit the server address of any [agent](agent.md) that used the
  old address.

## Upgrading and downgrading

- Back up first, and have a copy of the secret key. See
  [upgrading](upgrading.md#before-every-upgrade).
- Upgrading applies forward-only migrations at start-up
  ([upgrading](upgrading.md#what-happens-at-start-up)). A long migration can
  make the health check report unhealthy for a while.
- Downgrading is not supported. An older Waywatch refuses to start on a newer
  database. To go back: stop Waywatch, restore a backup made before the
  upgrade with the older binary or image, and start it. Anything recorded
  since that backup is lost. See
  [Downgrading](upgrading.md#downgrading-is-not-supported).

## Disaster-recovery checklist

Before you need it:

- [ ] A recent backup exists somewhere other than the Waywatch disk.
- [ ] `secret.key` (or `WAYWATCH_SECRET_KEY`) is stored separately from it.
- [ ] Your `compose.yml`, environment and proxy configuration are saved.
- [ ] You have tried a restore on a spare instance at least once.
- [ ] You know the administrator password, or can run
      `waywatch recover-account <username>` on the host
      ([troubleshooting](troubleshooting.md#locked-out)).

When it happens:

1. Stop Waywatch so nothing writes while you work.
2. If the database file is damaged, keep it for later; do not delete it.
3. Install the Waywatch version that wrote the backup (or newer).
4. Restore the secret key into the data directory or the environment.
5. Run `waywatch restore <backup-file>`.
6. Start Waywatch; check for `waywatch started` and no migration errors in
   the log ([troubleshooting](troubleshooting.md#getting-logs)).
7. Check **Servers** and re-enter the API key of any server that reports a
   credential decrypt error; do the same for notification channels and
   integrations. That means the secret key does not match the backup.
8. Check **Settings → Backups** for new automatic backups, and make a manual
   one.
9. Delete the `waywatch.db.pre-restore-*` files once you are satisfied.

Plays that happened between the last backup and the failure are not in the
backup. Media server history can fill part of that gap through
[History → Import](imports.md) (sources that keep their own records, such as
the Playback Reporting plugin, Silo or Tautulli).
