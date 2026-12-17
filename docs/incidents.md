# Incidents, uptime and the public status page

The **Incidents** page (permission `incidents.view`) has three tabs:

- **Incidents**: outages that Waywatch detected and incidents an
  administrator opened.
- **Uptime**: availability per server over 24 h, 7 d, 30 d and 90 d, with
  one bar per day.
- **Maintenance**: planned windows that suppress automatic incidents and
  availability notifications.

Opening, updating, resolving and deleting incidents, and scheduling
maintenance, need `incidents.manage`. The built-in roles are seeded by
migration `0007`:

- *admin* holds everything;
- *operator* holds `incidents.view` and `incidents.manage`;
- *viewer* holds `incidents.view`.

The public status page is configured under **Settings → Status page**, which
needs `settings.manage`.

Accounts restricted to some servers see two kinds of incidents: incidents
not tied to a server, and incidents that affect one of their servers. They
can manage only incidents and windows whose servers are all within their
scope. They cannot create incidents or maintenance that apply to every
server, and they cannot change the status page.

## Automatic incidents

The built-in source is Waywatch's own polling. The session tracker marks a
server *offline* after two failed polls in a row. An incident opens if the
server is still offline **2 minutes** later. A short blip therefore opens
nothing.

An automatic incident records evidence:

- that it was observed from the Waywatch host;
- the last error;
- the number of failed polls;
- the last successful poll.

When the server answers again, the incident is resolved with a *recovered*
entry.

**Flapping.** If the same server fails again within **15 minutes** of
recovering, Waywatch reopens the same incident (*reopened*) and increments
its reopen count. It does not open a new incident.

**Restarts.** When Waywatch starts, it compares open automatic incidents with
the servers' current state. Disabling monitoring of a server resolves its
open automatic incident.

## Manual incidents

An administrator can open an incident for a problem Waywatch cannot see, such
as slow remote streams or an ISP outage. A manual incident has:

- a title and a severity (minor, major or critical);
- optional affected servers;
- an optional start time (up to a year back);
- an optional first update.

Updates are added to the timeline. *Resolve* and *Reopen* also add an entry.
Deleting an incident needs a confirmation (`?confirm=true` in the API) and
removes its timeline and evidence. All of these actions are written to the
audit log.

## Maintenance windows

A window has:

- a title and a description;
- a start and an end (at most 31 days long);
- either every server or a list of servers;
- a *public* flag.

While a window covers a server:

- no automatic incident opens for it. If the server is still down when the
  window ends, the incident opens counting from the end of the window;
- `server.offline` and `server.restored` notifications are suppressed,
  escalations included. They are logged in the delivery log as `suppressed`
  with reason `maintenance` (see [notifications.md](notifications.md));
- that time is excluded from uptime.

Changing or deleting a window recalculates the uptime of the days it covers.

## Uptime

Uptime is **time-weighted** and **measured from the Waywatch host**. This
definition is different from the *share of polls* that
`GET /api/v1/servers/{id}/checks` reports.

- Each poll result stands for the time until the next poll, up to **5
  minutes**. A longer gap counts as *no data*: it is neither up nor down.
- Time inside a maintenance window that covers the server is *maintenance*.
  It is excluded from the percentage.
- Uptime % = up time ÷ (up time + down time). With no up or down time, the
  value is *no data*. It is never shown as 100 %.
- **24 h** is computed from the raw polls. **7 d / 30 d / 90 d** and the daily
  bars come from daily rollups (UTC days, today included). The rollups for
  today and yesterday are refreshed every 5 minutes. Older days are
  recalculated when a maintenance window that covers them changes.

The UI shows percentages rounded down, so 99.999 % reads as 99.99 % and never
as 100 %.

## Extension point: remote probes and host agents

Waywatch ships only its own polling as a source. Other sources can feed the
same engine without any change to it:

```go
// internal/incidents
type Observation struct {
	ServerID int64     // the monitored server
	Source   string    // e.g. "probe:fra-1" or "agent:nas"; "waywatch" is reserved
	Region   string    // optional, e.g. "eu-central"
	At       time.Time // when the verdict was made
	Down     bool      // the source's current verdict
	Detail   string    // short error text, kept as internal evidence
}
```

A source can deliver observations in two ways:

- publish them on the event hub topic `events.TopicAvailability`
  (`"availability.observation"`);
- call `(*incidents.Service).Report`, which does not block and returns
  `false` when the queue is full.

Each *(server, source, region)* is tracked separately. Each gets its own open
delay, flap handling and incidents. A regional probe that sees an outage
therefore does not resolve, or open, the incidents of another source. These
incidents carry the source and region, so the UI shows who detected them.

Remote probes ([agent.md](agent.md)) feed this automatically. Every result
of an HTTP, TCP, DNS or latency check that is linked to a media server becomes
an observation whose source is the agent and check and whose region is the
agent's location. TLS, range and throughput checks measure quality, not
reachability, and never open outage incidents.

Uptime and the status page are still computed only from Waywatch's own polls.
A probe that feeds uptime would need its own check storage.

## Public status page

The page is **off by default**. When an administrator enables it, two things
become available without signing in:

- `/status`: a page in the normal UI bundle, served under the same Content
  Security Policy;
- `GET /api/v1/public/status`: the JSON document the page reads.

When the page is disabled, both answer *not found*. The JSON is cached for
30 seconds. Each client IP may request it at most 120 times a minute.

The configuration sets:

- the title, description, footer and an optional accent colour;
- which servers appear, each under a **public name** that the administrator
  chooses. The editor warns when a name looks like an address or hostname;
- whether uptime figures and daily bars are shown;
- whether automatic outage incidents of listed servers are published;
- how many days of resolved incidents are listed (1–90, default 14).

### What is published

The document contains:

- the overall state;
- each listed server's public name, current state (operational, degraded,
  outage, maintenance or no data) and, optionally, its uptime;
- incidents marked **public** that are not tied to a server or affect a
  listed server. Each shows its *public title* (or "Service disruption"),
  severity, times, the public names of affected servers, and **only the
  updates marked public**. The first update of a manual incident is public
  only if *Publish the first update too* is ticked;
- automatic incidents, but only if *Publish automatic outage incidents* is
  on. Their updates use fixed generic text, and their evidence is never
  included;
- maintenance windows marked public.

### What is never published

The document never contains:

- users, sessions or activity;
- IP addresses, hostnames or URLs;
- server names or ids;
- internal titles, internal updates, authors or evidence.

`internal/incidents` and `internal/api` have tests that seed all of these
and check that none of them appears in the public document.

## Retention

| Table | Kept by default | Shortest period |
|---|---|---|
| `incidents`, `incident_servers`, `incident_updates` | Resolved incidents for 365 days after they were resolved. Open incidents are kept. At most 500 updates per incident. | 90 days |
| `maintenance_windows` | 365 days after the window ended | 90 days |
| `uptime_daily` | 400 days (one row per server per UTC day) | 90 days |

These are retention policies (**Resolved incidents**, **Maintenance
windows**, **Daily uptime history**): change them under Settings → Privacy &
data retention. The daily retention job prunes them; see
[privacy.md](privacy.md#retention). None can be shorter than 90 days, because
the uptime views and the status page history look back that far.
Uptime uses Waywatch's poll history (`server_checks`), which is kept by the
sessions subsystem.

## API

| Method | Path | Permission |
|---|---|---|
| GET | `/api/v1/incidents?status=&server_id=&from=&to=&before=&limit=` | `incidents.view` |
| POST | `/api/v1/incidents` | `incidents.manage` |
| GET | `/api/v1/incidents/{id}` | `incidents.view` |
| PATCH | `/api/v1/incidents/{id}` | `incidents.manage` |
| DELETE | `/api/v1/incidents/{id}?confirm=true` | `incidents.manage` |
| POST | `/api/v1/incidents/{id}/updates` | `incidents.manage` |
| GET | `/api/v1/uptime?days=` | `incidents.view` |
| GET | `/api/v1/maintenance?scope=upcoming\|all` | `incidents.view` |
| POST | `/api/v1/maintenance` | `incidents.manage` |
| PATCH | `/api/v1/maintenance/{id}` | `incidents.manage` |
| DELETE | `/api/v1/maintenance/{id}?confirm=true` | `incidents.manage` |
| GET, PATCH | `/api/v1/status-page` | `settings.manage` |
| GET | `/api/v1/public/status` | none (only when enabled) |
