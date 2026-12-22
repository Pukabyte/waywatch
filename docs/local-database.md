# Local database (optional)

By default Waywatch reads everything from a media server's API. For large
libraries that is slow, because the API has to be paged. You can optionally
give a server a **local database file**: the media server's own SQLite
database, mounted read-only into the Waywatch container. Where an adapter
supports it, Waywatch reads from that file instead, which is much faster.

The setting is per server and off by default. Leave it empty to use the API only.

## What it speeds up

Support is provider and feature specific. Plex, Emby and Silo Test responses
list each checked feature as `local`, `api`, or `fallback` after checking the
schema it actually needs. `fallback` means the connection is readable but that
feature will use the server API until its schema is compatible.

- **Plex:** libraries, inventory, recently added and users can read locally.
  Devices also read locally when the `devices.product` column exists. Plex
  history stays API-based.
- **Emby:** library inventory can read `library.db` locally when its catalog
  schema is supported (currently Emby 4.11 movie/TV catalogs). Playback Reporting history imports read the sibling
  `playback_reporting.db`. Library configuration, recently added, users and
  devices stay API-based. Both database files are opened read-only.
- **Silo:** libraries, inventory, recently added, users and finished-play
  history can read locally. Devices stay API-based.

The test reports schema compatibility, not an assurance that a later read
cannot fall back after a server upgrade or a transient database error.

Live sessions are never read this way. They only exist in the media server's
memory, so they always come from the API or WebSocket.

## Docker example

Mount the media server's data directory read-only, and mount the directory,
not just the file. SQLite databases in WAL mode keep `-wal` and `-shm` files
next to the database, and Waywatch needs to see them to read current data.

```yaml
services:
  waywatch:
    volumes:
      - waywatch-data:/data
      - /path/to/emby/data:/media-db:ro
```

Then, in **Servers**, edit the server and set **Local database file** to
`/media-db/library.db` (the path inside the Waywatch container). Use **Test**
to check the connection and each supported feature. The file does not have to
exist when you save.

## Silo (PostgreSQL)

Silo keeps its data in PostgreSQL, not SQLite, so for Silo the setting is a
connection URL instead of a file path:

```
postgres://waywatch:PASSWORD@silo-host:5432/silo
```

Create a dedicated read-only role. Do not reuse Silo's own account:

```sql
CREATE ROLE waywatch LOGIN PASSWORD '...';
GRANT CONNECT ON DATABASE silo TO waywatch;
GRANT USAGE ON SCHEMA public TO waywatch;
GRANT SELECT ON ALL TABLES IN SCHEMA public TO waywatch;
```

Reaching the database:

- Silo's PostgreSQL listens on 127.0.0.1:5432 inside its container. Either
  expose it on an interface Waywatch can reach (publish the port, or bind it to
  a private network address) or run Waywatch on the same Docker network.
- Allow the role in `pg_hba.conf`, for example
  `host silo waywatch 172.18.0.0/16 scram-sha-256`, and make sure
  `listen_addresses` includes the address you use. Do not expose the port to
  the internet.

Waywatch opens every PostgreSQL session read-only (`default_transaction_read_only=on`,
a 30 second statement timeout, at most two connections, application name
`waywatch`). Scans are batched and throttled so they do not compete with
playback.

The URL contains a password, so it is treated as a secret: it is stored
encrypted like the server API key, never returned by the API or shown again
(the form shows only the URL without its password), and never logged. When
editing a server, leave the field empty to keep the saved connection, or use
Remove to clear it. The Test button reports whether the session is read-only
and the PostgreSQL version. Only people with the server management permission
(owner-level) can set or change it.

## Fallback behaviour

If the file is missing, locked, unreadable or does not have the tables and
columns Waywatch expects (for example after a media server upgrade), Waywatch
logs a warning (at most one a minute per read) and uses the API for that read.
Nothing breaks; it is just slower.

## Safety

- The file is opened with `mode=ro` and `query_only` set, so Waywatch cannot
  write to it, and the read-only mount enforces that at the operating system level.
- Reads are short and use a busy timeout, so they do not hold the media
  server's database open.
- The test endpoint reports only the file name and a short error, never the
  database contents.

## Security

The path or URL is an administrator-only setting (the same permission as editing a
server). Only grant that permission to people you trust to choose which
files inside the container Waywatch opens. Mount only the directory the media
server's database lives in, read-only.

## Emby catalog continuation

New inventory passes can use the local catalog. Existing API cursors stay on
the API until that listing finishes; they are never reinterpreted as database
positions. Local cursors are source-specific and never become API positions.

Reading a large library through the API takes thousands of requests, so
Waywatch avoids it where it can:

- If the database cannot be read part way through a listing, the position is
  kept and tried again every 15 minutes. After an hour without success, that
  library is listed from the beginning through the API.
- If the option was turned off, or the server now runs an unsupported version,
  waiting cannot help and the API listing starts at once.
- A new listing uses the API at once when the database is missing or
  unsupported. If Emby itself does not answer, it is tried again later.

Emby library configuration still comes from the API because collection type
is stored outside `library.db`. Mount the entire data directory, including
WAL/SHM sidecars. Local catalog reads do not enable changed-since scans.

For Emby alternate versions with ambiguous presentation keys, selected item
metadata is enriched through a bounded API id lookup so multi-source sizes
retain API semantics. Normal inventory pages are database reads. Unknown native HDR mappings receive canonical API metadata for only the
affected ids, at most one request per page. If the request fails, the position
is kept for retry. Items the server does not know, such as leftover database
rows, are left out, as they are from an API listing. Unknown enum values are
never guessed. The server version is checked at most every 10 minutes.
