# Upgrading, backups and restore

## Before every upgrade

1. Read the [changelog](../CHANGELOG.md) entries between your version and the
   new one. Waywatch is pre-release; until 1.0, any release may change
   behaviour.
2. Make a backup: **Settings → Backups → Create backup**, or
   `POST /api/v1/backups` with a token that has `settings.manage`. The backup
   is checked with SQLite's integrity check before it is listed.
3. Make sure you have a copy of `secret.key` (or your `WAYWATCH_SECRET_KEY`).
   Backups never contain it; see [The secret key](#the-secret-key).
4. Copy the backup off the machine if the disk itself is at risk: download it
   from **Settings → Backups**, or copy it from `<data-dir>/backups/`.

## Upgrading

### Docker Compose

```sh
docker compose pull
docker compose up -d
docker compose logs -f waywatch
```

Pin a version instead of `latest` to upgrade deliberately: images are tagged
`X.Y.Z` and `X.Y` for each release, and `latest` points at the newest final
release (pre-releases such as `0.2.0-beta.1` only get their own tag).

```yaml
    image: ghcr.io/taakoofficial/waywatch:0.2
```

### Binary

Stop the service, replace the binary, start it again:

```sh
sudo systemctl stop waywatch
sudo install -m 0755 waywatch-<new-version>-linux-amd64 /usr/local/bin/waywatch
sudo systemctl start waywatch
journalctl -u waywatch -n 50
```

On Windows and macOS, stop the running process (or scheduled task / launch
agent), replace the file and start it again.

### What happens at start-up

Waywatch applies any new database migrations before it starts serving:

- Migrations are **forward-only**. Each one runs once, in order, inside a
  transaction; a migration that fails is rolled back and Waywatch stops with
  `migration NNNN_name.sql: <error>`, leaving the database as it was before
  that migration.
- Migrations can take a while on a large database: for example, migration
  0020 (play rollups and the history search index) took about 32 s on a
  database with 1 million plays, and statistics are then filled in by a
  background job over the next minutes (see
  [performance](performance.md#play-rollups)). The health check reports
  unhealthy until the server is listening; the container's 10-second start
  period may not cover a long migration, so a restart policy that kills
  unhealthy containers can interrupt it. Plain `restart: unless-stopped` does
  not.
- The log line `waywatch started` with the version marks a successful
  upgrade.

Upgrading never deletes data on its own: new retention policies keep
history forever by default, and only operational data with a documented
default period is pruned ([privacy.md](privacy.md#retention)).

## Downgrading is not supported

A database that has been opened by a newer Waywatch carries that version's
schema. An older Waywatch refuses to start on it:

```text
waywatch: database schema version 11 is newer than this Waywatch build supports (10); upgrade Waywatch or restore a backup
```

To go back to an older version, stop Waywatch, restore a backup made
**before** the upgrade with the older binary ([below](#restoring-a-backup)),
and start the older version. Anything recorded since that backup is lost.

## Backups

| | |
|---|---|
| What | A full copy of the database, written with SQLite's `VACUUM INTO`, which is consistent even while Waywatch is running. Each backup is opened afterwards and checked with `PRAGMA integrity_check` before it is reported. |
| Where | `<data-dir>/backups/`, named `waywatch-YYYYMMDD-HHMMSS-auto.db` or `-manual.db` (UTC). |
| Automatic | Every 24 hours of uptime (the first one 24 hours after start). The 7 newest automatic backups are kept. A failure is logged as `automatic backup failed`. |
| Manual | **Settings → Backups**, or `POST /api/v1/backups`. Never deleted automatically. |
| Download / delete | **Settings → Backups**, or `GET` / `DELETE /api/v1/backups/{name}` (permission `settings.manage`). |
| Not included | `secret.key`, uploaded import files. |

Backups are not encrypted, and they contain everything in the database:
history, user names, IP addresses if stored, accounts (password hashes) and
the encrypted credentials. Store copies as carefully as the data directory.
A backup made before a deletion still contains the deleted data
([privacy.md](privacy.md#deleting-history)).

You can also back up by copying the whole data directory while Waywatch is
**stopped**. Copying `waywatch.db` while it runs can produce an inconsistent
copy, because recent changes may still be in `waywatch.db-wal`.

## Restoring a backup

`waywatch restore` replaces the database with a backup. **Stop Waywatch
first**; the command does not check whether it is running.

The command:

1. verifies the backup (integrity check, and that it is a Waywatch database)
   and refuses to continue otherwise (`restore failed: refusing to restore:
   ...`);
2. moves the current `waywatch.db` (and its `-wal`/`-shm` files) aside as
   `waywatch.db.pre-restore-YYYYMMDD-HHMMSS`;
3. copies the backup into place.

When Waywatch starts again, it applies any migrations the backup is missing,
so a backup from an older version can be restored into a newer one. A backup
from a newer version cannot be used by an older one (see
[Downgrading](#downgrading-is-not-supported)).

### Docker Compose

```sh
docker compose stop waywatch
docker compose run --rm waywatch restore /data/backups/waywatch-20261201-030000-auto.db
docker compose start waywatch
```

The container image's entry point is the `waywatch` binary, so `restore` is
passed straight to it; the data directory is `/data` inside the container.
To restore a backup downloaded elsewhere, copy it into `./data/backups/`
first (owned by UID 65532).

### Binary

```sh
sudo systemctl stop waywatch
sudo waywatch restore /var/lib/waywatch/backups/waywatch-20261201-030000-auto.db --data-dir /var/lib/waywatch
sudo systemctl start waywatch
```

Flags go after the file name. If you ran the command as another user than
the service, make sure the restored `waywatch.db` is owned by the service
user (`DynamicUser=yes` services are fixed up automatically at the next
start).

After checking that everything is right, delete the
`waywatch.db.pre-restore-*` files.

### To a new machine

1. Install Waywatch on the new machine but do not start it (or stop it).
2. Copy `secret.key` into the new data directory (or set the same
   `WAYWATCH_SECRET_KEY`), and copy the backup file.
3. Run `waywatch restore` as above, then start Waywatch.

## The secret key

Media server API keys, notification channel secrets (webhook URLs, bot
tokens, SMTP passwords) and integration credentials are encrypted with the
key in `<data-dir>/secret.key`, or with `WAYWATCH_SECRET_KEY` when that is
set. The key is created on first start and is never stored in the database or
in backups.

- **Keep a copy** of the key apart from the database backups, for example in
  a password manager.
- **Keep the same key** across upgrades and moves. Moving from the file to
  `WAYWATCH_SECRET_KEY` is safe if you put the file's contents in the
  variable; the variable wins when both exist.
- **Do not replace the key** while the database holds credentials encrypted
  with another one.

If the key is lost or replaced, Waywatch still starts, history, statistics,
accounts and settings are intact, but nothing encrypted can be read: media
servers fail with `server N credential: decrypt failed: wrong secret key or
corrupt data`, and notification channels and integrations fail similarly.
Re-enter the credentials: edit each media server and enter its API key
again, and re-enter the secret fields of each notification channel and
integration. There is no other way to recover them.

A corrupt key file stops start-up with `secret key file <path> is corrupt`.
If the file is deleted, a new key is generated at the next start, which has
the same effect as losing it.
