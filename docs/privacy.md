# Privacy and data retention

Waywatch records what people watch on your media servers. This page lists
what it stores, where, how long it keeps it, and how to delete it.

Everything here is under **Settings → Privacy & data retention** (needs the
`settings.manage` permission). The setup wizard asks for the IP choices once
and links here for the rest.

## No external telemetry

Waywatch sends nothing to anyone except the media servers and notification
channels you configure, and the services described in the sections below. There is no usage reporting, crash reporting or update
check. By default it does no **geolocation** at all. Geolocation is opt-in and
fully offline: an administrator can point Waywatch at a database file on the
same machine (see [Geolocation](#geolocation-optional)), and addresses are
then looked up in that file only. It never uses an outside service.

### Browser push notifications

Browser push sends data to a service you did not name yourself. It happens only after an administrator creates a
**Browser push** channel and a person turns on browser notifications on a
device (Notifications → Inbox). The browser then chooses its vendor's push
service, and Waywatch sends each notification there:

- **Chrome and Edge:** Google (`fcm.googleapis.com`). Edge can also use
  Microsoft's service (`*.notify.windows.com`).
- **Firefox:** Mozilla (`updates.push.services.mozilla.com`).
- **Safari:** Apple (`*.push.apple.com`).

What the push service gets:

- **The message, encrypted end to end** (RFC 8291). Only that browser can
  read it. The content is the title and text the in-app inbox shows, plus a
  link to the inbox. It never contains secrets, IP addresses or API keys.
- **Metadata it can see:** when each message is sent, its padded size, its
  urgency and how long to keep it.
- **The VAPID public key** of this Waywatch instance, a signature, and the
  contact address the administrator entered (RFC 8292).

Push requests go only to public addresses over verified HTTPS. Private,
loopback and link-local addresses are refused when the connection is made,
and redirects are not followed.

Each browser's push address and keys are stored encrypted in
`push_subscriptions`. Signing out from the menu, turning notifications off,
or removing the device from the list deletes that browser's entry.
Subscriptions that the push service reports as expired are deleted
automatically. Deleting the channel stops all sending.

### Badge packs

When an administrator sets a badge pack ([appearance.md](appearance.md#quality-badges)),
the Waywatch server downloads the pack once from its address, and its images from
the addresses in the pack as they are first shown. Those hosts see the address of
the Waywatch server and which badge images it asks for, and nothing about viewers
or titles. Browsers get the images from Waywatch. Only public `https` addresses
are contacted. Off by default.

### Artwork of Silo servers

A Silo server can answer with links to artwork on other hosts. Waywatch then
downloads the picture itself, from these hosts only: `image.tmdb.org` (TMDB),
`img.mediux.io` (MediUX) and `artworks.thetvdb.com` (TheTVDB). The host sees the
address of the Waywatch server and which picture it asks for, and so which title
somebody is looking at. It gets no viewer names, addresses, cookies or API keys.
Browsers get the pictures from Waywatch. Only public addresses over verified
HTTPS are contacted. Artwork that Silo serves itself, and that of Emby, Jellyfin
and Plex, still comes from your own server.

## What is stored, and where

Everything lives in one SQLite database, `waywatch.db`, in the data directory
(`/data` in the container). Backups are copies of that file in `backups/`.

| Data | Table | Contains |
| --- | --- | --- |
| Playback history | `plays` | Who played what (including the Silo profile), when, on which device and client, how (direct play, transcode), progress, and the client IP address the media server reported |
| Event timelines | `play_events` | Start, pause, resume, seek, stop and similar events of each play |
| Media users | `media_users` | Each server's user accounts: id, name, admin and disabled flags, first and last seen, and, only if an administrator enters it or turns on reading it, an email address and a WHMCS client ID. Email addresses are off by default, shown only to accounts that manage users, and for Plex servers are read from plex.tv ([users.md](users.md#contact-details)). Backups contain them |
| People, labels and groups | `people`, `labels`, `media_user_labels`, `media_users.person_id`, `media_users.auto_linked`, `people_link_ignores` | Names and notes of linked people, which accounts are linked (and whether Waywatch linked them itself), the accounts an administrator unlinked (never linked automatically again), and the labels and groups assigned to accounts. Accounts with the same name on different servers are linked automatically unless an administrator turns that off in Settings; no outside service is involved and only names already stored are compared ([users.md](users.md)) |
| Devices | `devices` | Client devices: name, client, version, last user. No IP addresses |
| Libraries | `libraries`, `library_snapshots` | Library names and item counts, one count per library per day |
| Library items | `library_items`, `library_names`, `library_item_names`, `library_item_tags` (from earlier versions, emptied after the upgrade), `library_item_events`, `library_sync`, `library_sync_libraries` | Each library item's title, type, format, size, genres, cast and external ids, when it was added and removed, and the sync state. Media metadata only: nothing about viewers, and no file paths. See [library.md](library.md) |
| Reachability | `server_checks` | One row per poll of each server: success and latency |
| Notifications | `notification_deliveries`, `notifications_inapp` | Delivery log and inbox. Message text can include user names and titles |
| Browser push | `push_subscriptions`, `settings` | Per account, each browser that turned on notifications: a label such as "Firefox on Linux", the push service host, and, encrypted, its push address and keys. The instance's VAPID key pair, with the private key encrypted |
| Waywatch accounts | `accounts`, `auth_sessions`, `api_tokens` | Local accounts (Argon2id password hashes), sign-ins with their IP address and browser, hashed API tokens |
| Audit log | `audit_log` | Administrative actions with the account and IP address that made them |
| Settings | `settings` | Privacy and retention choices, and the badge pack |
| Imports | `imports`, `import_rows`, `data/imports/` | Import records (source, counts, who ran it), and while an import is unfinished, its uploaded file and parsed rows. Client IP addresses are imported only when chosen; see [imports.md](imports.md#privacy) |
| Reports | `reports`, `report_runs` | Report definitions, and each run's status, error and per-channel results |
| Diagnostics | `diag_play_samples`, `diag_endpoints`, `diag_endpoint_results`, `diag_endpoint_groups`, `diag_endpoint_group_members`, `diag_comparisons`, `diag_comparison_points` | Transcoder measurements per play (no user names or addresses), endpoint tests and their results, endpoint groups and their comparisons |
| Incidents | `incidents`, `incident_updates`, `maintenance_windows`, `uptime_daily` | Incidents with their timelines and authors, maintenance windows, one uptime summary per server per day |
| Rules | `rules`, `rule_events` | Rule definitions and the activity log; log entries name the matched users, titles and devices, never IP addresses |
| Infrastructure | `infra_agents`, `infra_metrics`, `infra_probe_checks`, `infra_probe_results`, `infra_enrollments` | Agents (name, location, hostname, operating system, last address they connected from), host metrics, probe checks and results, enrollment token hashes |

Media server API keys and notification secrets are encrypted with
`secret.key`, which is never in the database or in backups.

## IP addresses

Media servers report the address each viewer connects from. Two settings
control it:

**Storage** (applied as each address arrives, before it is stored or shown live):

| Setting | Stored |
| --- | --- |
| Full address (default) | The address as the media server reported it |
| Network only | The /24 network for IPv4 or the /48 network for IPv6, e.g. `203.0.113.0/24` |
| Do not store | Nothing |

Local-or-remote is decided by the adapter from the full address before this
step, so it stays accurate in every mode. Changing the setting affects new and
ongoing plays; addresses already stored keep their form until the IP
retention period clears them.

**Masking** (applied in every API response for accounts and API tokens
without `users.view_ip`):

| Setting | Shown |
| --- | --- |
| Hidden (default) | Nothing |
| Network only | The /24 or /48 network, never the full address |

Masking covers every place an address appears: the live sessions list, the
live event stream (SSE), history lists and detail, CSV and JSON exports, user
profiles and the audit log. The built-in `viewer` role does not have
`users.view_ip`; `admin` and `operator` do.

## Geolocation (optional)

Off by default. When it is off, nothing in Waywatch looks up where an address
is, and the interface is unchanged.

To turn it on, an administrator (`settings.manage`) sets the absolute path of a
MaxMind-format database file (`.mmdb`) in Settings → Privacy → Geolocation
(`PATCH /api/v1/geo/settings`). Free options that work:

- **DB-IP Lite** (City Lite or Country Lite, CC BY 4.0, from db-ip.com), or
- **GeoLite2-City / GeoLite2-Country** (free MaxMind account and its licence
  terms, from maxmind.com).

You download the file yourself and put it where Waywatch can read it, for
example in the data directory or a mounted volume (in a container, mount it
read-only). Waywatch never downloads, updates or uploads anything: to refresh
the data, replace the file and save the setting again. On Windows the file
stays open while Waywatch has it loaded; clear the setting before replacing it.
Please read the database's own licence and attribution terms; Waywatch does
not ship any database.

What it does and does not do:

- **Nothing leaves the machine.** Lookups are reads of the local file. No
  request is made to any service, and no coordinates or places are stored:
  locations are computed when a page is read from the addresses already stored
  on plays, and cached in memory only.
- **Private and LAN addresses** (RFC 1918, loopback, link-local, IPv6 unique
  local and the 100.64.0.0/10 shared range used by Tailscale and carrier NAT)
  show as "Local network".
- **The IP settings still apply.** With "Do not store", there are no addresses
  to locate. With "Network only", the stored network is looked up, which is
  accurate to the country and usually the region. Accounts without
  `users.view_ip` get no locations when masking is "Hidden", and countries
  only (never cities) when masking is "Network only". The same applies to the
  per-user and per-person place lists.
- **Accuracy.** IP geolocation is approximate: VPNs, mobile carriers and
  proxies give wrong or distant places, and free databases are coarse at city
  level. Treat it as a hint.

Where it appears: the **Locations** cards on Analytics (plays and users by
country, and by city with a simple border-less map when the database has
cities), and the places an account or person played from through the API.
Deleting history or forgetting a user removes the addresses and so the
locations. Backups contain no locations, and the database file path is the
only thing saved.

Tested with a database built by the test suite in the MaxMind DB format; not
yet checked against a real GeoLite2 or DB-IP file or on live servers.

## Retention

A retention job runs 15 minutes after start-up and then daily. It removes
expired rows in batches of 1 000, pausing between batches, so history writes
never wait long. Defaults never delete playback history: upgrading Waywatch
does not remove anything you have not chosen to remove. Operational data
(checks, notifications, reports, diagnostics, incidents, rules,
infrastructure) has the finite defaults below; each is listed in the settings
page with its group.

| Policy | Default | Limits | What happens |
| --- | --- | --- | --- |
| Playback history | Forever | ≥ 1 day | Finished plays older than the period are deleted with their timelines. Statistics no longer count them. Plays in progress are never touched |
| Short play attempts | Forever | ≥ 1 day | Attempts [too short to count as a play](metrics.md#short-attempts) are deleted. The playback history period also applies to them |
| Playback event timelines | Forever | ≥ 1 day | Timeline events are deleted; the plays and their totals stay |
| IP addresses | Forever | ≥ 1 day | Addresses on finished plays, audit log entries and sign-in sessions are blanked; the rows stay |
| Server reachability checks | 90 days | ≥ 1 day | Deleted. The uptime summary looks back at most 90 days |
| Library size snapshots | Forever | ≥ 1 day | Deleted |
| Library additions and removals | Forever | ≥ 1 day | Change entries are deleted; tracked items stay |
| Removed library items | 365 days | ≥ 1 day | Items removed from their server longer ago than the period are deleted with their genres and cast. Present items are never touched. A pruned item that comes back is announced as new again |
| Audit log | Forever | ≥ 30 days | Deleted |
| Notification delivery log | 30 days | 1–30 days | Deleted. The notification engine also prunes it hourly to 30 days and 10 000 entries |
| In-app notifications | 90 days | 1–90 days | Deleted. The notification engine also prunes it hourly to 90 days and 2 000 notifications |
| Sign-in sessions | 30 days (fixed) | — | A sign-in lasts at most 30 days, or 7 days unused; expired ones are removed hourly |
| Unfinished imports | 1 day (fixed) | — | Uploaded file and staged rows of an import not committed within 24 hours of its last change. Removed by the import service, which checks hourly |
| Report run history | 180 days | ≥ 1 day | Deleted. Each report also keeps only its newest 100 runs |
| Transcoder samples | 180 days | ≥ 1 day | Deleted by the time the play was last sampled; the plays stay. Also deleted with their play |
| Endpoint test results | 90 days | ≥ 1 day | Deleted. Each endpoint also keeps only its newest 50 results |
| Endpoint comparisons | 90 days | ≥ 1 day | Deleted with their per-endpoint numbers. Each group also keeps only its newest 500 comparisons |
| Resolved incidents | 365 days | ≥ 90 days | Resolved incidents with their timelines, by resolution time. Open incidents are never touched |
| Maintenance windows | 365 days | ≥ 90 days | Deleted by end time; current and upcoming windows are never touched |
| Daily uptime history | 400 days | ≥ 90 days | Deleted. The uptime views and the status page look back 90 days |
| Rule activity log | 30 days | ≥ 1 day | Deleted. The rule engine also caps the log at 20 000 entries hourly |
| Alert state | 7 days (fixed) | — | Cooldowns, holds, pending escalations and open episodes of notification and automated rules. Removed hourly by the engines when their rule, agent, probe check or server is deleted, or when they are older than they can matter (at most 7 days) |
| Host metrics: raw samples | 1 day (fixed) | — | Removed hourly by the infrastructure service after they are rolled up |
| Host metrics: 5-minute averages | 8 days (fixed) | — | Removed hourly by the infrastructure service after they are rolled up |
| Host metrics: hourly averages | 90 days | 8–90 days | Deleted. Charts cover at most 90 days |
| Remote probe results | 7 days | ≥ 1 day | Deleted |
| Expired enrollment tokens | 7 days | ≥ 1 day | Agent enrollment tokens, counted from their expiry. Enrolled agents are not affected |

The age of a play is its start time. A row exactly at the cutoff is kept.

Fixed policies are listed so every stored kind of data is visible in one
place, but cannot be changed. Those removed by their own module on a finer
schedule (unfinished imports and the raw and 5-minute host metrics) never
show anything as due for the daily job, and **Run now** does not touch them.

**Shortening a period never deletes anything silently.** The settings page
shows how many rows each change would remove. If a shorter period would
remove existing rows, saving requires an explicit confirmation (the API
answers `409 confirmation_required` with the counts until the request
carries `confirm: true`). The rows are then removed at the next run, or
right away with **Run now**. Every change and every manual run is recorded in
the audit log.

### Disk space

SQLite keeps freed pages inside the file and reuses them for new rows, so
pruning stops the database from growing but does not shrink the file.
**Compact database** rewrites the file without its free space (`VACUUM`) and
switches it to incremental auto-vacuum; from then on every retention run gives
freed space back to the disk. Compacting pauses history writes while it runs
(seconds for small databases, minutes for very large ones) and needs free disk
space up to the size of the database. It deletes nothing.

## Deleting history

All deletions need the `history.delete` permission, are previewed before they
run, and are recorded in the audit log.

- **One play:** open it in History and delete it.
- **Selected history:** History → **Delete…** (or Settings → Privacy & data
  retention → Delete history). Choose any combination of server, user (taken
  from the History filter) and date range, count the matching plays, confirm.
  If the matching history changed between the count and the confirmation,
  nothing is deleted and the new count is shown.
- **Forget a user:** open the user's profile → **Forget user…** and type
  their name. This deletes their finished plays with timelines and IP
  addresses, and devices that only they used. It does not touch their account
  on the media server. Waywatch keeps the user entry itself (so the next
  inventory sync does not announce them as a new user) and records new
  playback as usual. A removed device that is used again appears as a new
  device. Notification texts already delivered are not changed.

Plays still in progress are never deleted; delete again once they finish.
Backups made before a deletion still contain the deleted data: delete or
replace those backups as well if the data must be gone everywhere.

## API

| Endpoint | Permission |
| --- | --- |
| `GET/PATCH /api/v1/privacy/settings` | `settings.manage` |
| `GET/PATCH /api/v1/geo/settings` | `settings.manage` |
| `GET /api/v1/geo/status`, `GET /api/v1/stats/locations` | `stats.view` (and `users.view_ip` for full detail, see Geolocation) |
| `GET /api/v1/users/{id}/addresses`, `GET /api/v1/people/{id}/addresses` | `users.view` (and `users.view_ip`, see IP addresses) |
| `GET /api/v1/users/shared-addresses`, `GET /api/v1/users/{id}/shared-addresses`, `GET /api/v1/people/{id}/shared-addresses` | `users.view` and `users.view_ip` |
| `GET /api/v1/users/{id}/locations`, `GET /api/v1/people/{id}/locations` | `users.view` (and `users.view_ip`, see Geolocation) |
| `GET /api/v1/privacy/storage`, `POST /api/v1/privacy/storage/compact` | `settings.manage` |
| `GET/PUT /api/v1/history/settings` (minimum watch time) | `settings.manage` |
| `GET/PATCH /api/v1/retention`, `POST /api/v1/retention/preview`, `POST /api/v1/retention/run` | `settings.manage` |
| `POST /api/v1/privacy/history/preview`, `POST /api/v1/privacy/history/delete` | `history.delete` |
| `GET/POST /api/v1/privacy/users/{id}/forget` | `history.delete` |

The OpenAPI document at `/api/v1/openapi.json` describes the parameters.

## For developers: retention policies

Any module that stores data with a lifetime registers a policy in
`internal/retention` from an `init` function. The settings page, previews,
confirmation and the daily job pick it up automatically.

```go
import "github.com/TaakoOfficial/waywatch/internal/retention"

func init() {
	retention.Register(retention.Policy{
		Key:         "incidents",           // stable; stored in settings
		Label:       "Incidents",
		Description: "Resolved incidents and their timelines.",
		Group:       "Monitoring",          // UI grouping
		DefaultDays: 0,                     // 0 = keep forever
		Table:       "incidents",           // rows of Table whose
		Column:      "resolved_at",         // Column (Unix ms) is older
		Where:       "resolved_at IS NOT NULL", // optional extra condition
	})
}
```

For anything that is not "delete rows older than X", set `Count` and `Prune`
instead of `Table`/`Column`:

- `Count(ctx, readDB, cutoffMS)` returns how many rows a run would affect.
- `Prune(ctx, writeDB, cutoffMS, limit)` affects at most `limit` rows in one
  short statement and returns how many it affected; it is called until it
  returns fewer than `limit`.

Other fields: `Unit` (what is counted, e.g. `"plays"`), `Action` (`"delete"`
or `"clear"`), `MinDays` (set when something the module shows needs that much
history), `MaxDays` (set when the module enforces its own ceiling or cannot
use older rows; "forever" is then not offered), `Fixed` (shown but not
adjustable) and `Note`.

Let the retention job be the only thing that deletes by age: do not also
prune the same rows on a timer in the module, or the administrator's choice
stops meaning anything. A module may keep limits of another kind (a row cap
per report, say) and should mention them in `Note`. When data must be pruned
on a finer schedule than daily (hourly working buffers, staging data with
files on disk), the module prunes it itself and registers a `Fixed` policy
with `OwnerPrunes: true` and no `Table`, `Count` or `Prune`: it is listed
with its period, never pruned by the job and never reported as due. Prefer `DefaultDays: 0` unless the data is high-volume and
short-lived: a finite default deletes existing data on upgrade without the
confirmation step. Add an index on the age column (a partial index if only
some rows qualify) so each batch is cheap.

Code that writes client IP addresses from somewhere other than the session
tracker (for example a history importer) should pass them through
`privacy.Service.IngestAddress` so the storage setting applies.
