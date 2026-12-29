# Automated rules

Automated rules watch playback and server health and do something when a
condition holds: send a notification, show a message to the viewer, or stop
the stream. They live on the **Rules** page and under `/api/v1/rules` (see the
OpenAPI document at `/api/v1/openapi.json`).

Rules are separate from [notification rules](notifications.md). A
notification rule routes one kind of event to channels. An automated rule
keeps state over time: it waits for a condition to persist, fires once per
episode, respects a cooldown, and can act on viewers. When an automated rule
notifies, it uses the notification system's channels, quiet hours, delivery
queue and delivery log. Delivery is not duplicated.

## Safety model

Acting on viewers is opt-in at every level. Nothing acts on a viewer until all
of these hold:

1. **Global switches.** *Settings → Rule enforcement* has two switches:
   *Allow rules to message viewers* and *Allow rules to stop streams*. Both
   are **off** on a new install. Turning one on needs the `settings.manage`
   permission and an explicit confirmation (`confirm: true` in the API).
   Accounts limited to specific servers cannot change them. Every change is
   audited (`rules.enforcement.updated`). If the stored value cannot be read,
   both switches are treated as off.
2. **Per rule.** Every rule has a **dry-run** flag, and new rules start in
   dry-run mode. A rule in dry run only records what it would have done. It
   does not notify and does not act. Separately, a rule only messages or stops
   if it is **opted in to enforcement** (`enforce: true`). Without that,
   message and stop are recorded as *skipped*.
3. **Permissions.** Creating and changing rules needs `rules.manage`. Saving a
   rule with enforcement on also needs `streams.message` (for message) and/or
   `streams.terminate` (for stop). The rule then acts on the authority of the
   account that saved it. Each save rebinds the rule to the saving account,
   so editing someone else's enforcing rule needs the same permissions.
   Before every action, the engine checks again that this account still
   exists, is enabled, holds the permission and can access the server. If any
   check fails, the action is skipped with the reason.
4. **Provider support.** Message and stop run only on servers whose provider
   supports them (the session-control capability). The editor shows these
   actions disabled, with the reason, when no covered server supports them,
   and lists the covered servers that do not.
5. **Observations.** Some conditions are observations for review, not
   evidence (see *Concurrent addresses* below). They can only notify. The
   registry refuses to register an observation that allows message or stop.

The checks run in this order, and the first one that fails is the reason
recorded in the activity log: observation → rule not opted in → global
switch off → no authorizing account → missing permission → no server access →
provider unsupported.

Every automated message or stop is written to the audit log as
`rule.session.messaged` or `rule.session.stopped`. The entry records the rule,
server, user, title, the authorizing account, the activity log entry and the
result, including errors. Creating, changing and deleting rules are audited as
`rule.created`, `rule.updated` and `rule.deleted`.

Waywatch never treats a VPN, a changing IP address or an approximate location
as proof of account sharing, and no condition claims to detect sharing. The
sharing conditions below are observations that put numbers in front of a
person; they cannot message or stop anything.

## Conditions

| Condition | Subject | Fires when | Actions | Replay |
|---|---|---|---|---|
| Too many concurrent streams (`concurrent_streams`) | User, or linked person | A user has more than *max streams* sessions. Paused sessions count unless excluded. With *combine linked accounts*, the sessions of every media account linked to the same person are counted together across servers. | notify, message, stop | Recorded plays |
| Too many transcodes on a server (`server_transcodes`) | Server | More than *max transcodes* sessions are transcoding. | notify, message, stop | Recorded plays (final method) |
| Streaming bandwidth above a limit (`server_bandwidth`) | Server | The summed bitrate of playing sessions is above *max Mbit/s*. This uses the bitrate the server reports, which is an estimate, not a measurement. | notify | Recorded plays |
| Repeated transcoding (`repeated_transcoding`) | User, or user + client app | At least *N* transcoded plays happen within the window (at most 24 h), optionally only for the given transcode reasons. | notify, message, stop | Recorded plays |
| Stream resolution (`stream_resolution`) | Session | A session streams video at or above a height (default 2000 pixels, which is 4K), measured on the original file or on what is delivered, optionally only transcodes or only direct play. | notify, message, stop | Recorded plays |
| New device (`new_device`) | Device | A device was added to the inventory for the first time within the window (5 min to 24 h). Uses the same definition of new as the New device detected notification trigger. | notify | Recorded plays |
| Server offline for too long (`server_offline`) | Server | Waywatch has not reached the server for *X* minutes. A server counts as offline after two failed polls in a row. | notify | Recorded reachability checks |
| Concurrent addresses (`concurrent_addresses`) | User, or linked person | A user's simultaneous sessions come from more distinct IP addresses than allowed. **Observation for review only.** VPNs, mobile networks, carrier NAT and travel all produce the same pattern. Addresses are never written to the activity log or to notifications, only their number. | notify only | Recorded plays with addresses |
| Many network addresses in a period (`distinct_addresses`) | User, or linked person | A user played from more distinct IP addresses within the *window* (5 min to 7 days, default 24 h) than *max addresses* (default 3). Plays still running count too. **Observation for review only**; only the number of addresses is ever recorded. | notify only | Recorded plays with addresses |
| Unusually many plays (`many_plays`) | User, or linked person | A user started more than *max plays* (default 200) within the *window* (5 min to 7 days, default 24 h), [short attempts](metrics.md#short-attempts) included. See [below](#unusually-many-plays). | notify only | None |
| Many people on one address (`shared_address`) | Address | More than *max people* (default 4) different people played from one IP address within the *look back* (1 to 365 days, default 30). **Observation for review only.** See [below](#shared-addresses). | notify only | None |
| Playing from a disabled account's address (`disabled_address`) | User | An enabled account, first seen within *only accounts newer than* (default 30 days, 0 for all), played from an IP address that someone else's disabled account used within the *look back* (default 180 days). **Observation for review only.** See [below](#shared-addresses). | notify only | None |
| Many devices in a period (`distinct_devices`) | User, or linked person | A user played from more distinct devices within the *window* (default 7 days) than *max devices* (default 5). A device is its id, or its name when the server gives no id; plays with neither are not counted. **Observation for review only.** | notify only | Recorded plays |
| Account sharing score (`sharing_score`) | User, or linked person | The account's [sharing score](#sharing-score) is at least *alert from score* (default 60 of 100). **Observation for review only.** | notify only | Recorded plays with addresses |
| Host CPU utilization (`host_cpu`) | Agent | A [monitoring agent](agent.md) reports host CPU utilization at or above *max percent* (default 90). | notify only | None |
| Host memory utilization (`host_memory`) | Agent | An agent reports memory in use at or above *max percent* (default 90). | notify only | None |
| GPU utilization (`host_gpu`) | Agent + GPU + measurement | A GPU's utilization, video encoder, video decoder or engine busy time is at or above *max percent* (default 90). *Measurement* picks one, or any. | notify only | None |
| Low disk space (`disk_space`) | Agent + mount point | A mount point is at least *max used percent* full (default 90; 0 turns it off) or has less than *min free GiB* free (0 turns it off). At least one limit is required. *Mounts* limits it to mount points as the agent reports them. | notify only | None |
| CDN slower than expected (`cdn_degraded`) | Endpoint group + CDN endpoint | An endpoint of kind CDN in an [endpoint group](cdn.md) is worse than *absolute limit* (throughput below Mbit/s, or first byte above ms; 0 turns it off) or worse than the group's origin endpoint in the same comparison by more than *worse than the origin by* % (default 25; 0 turns it off), in *consecutive comparisons* in a row (default 3). Measured from the Waywatch host, not from viewers. Groups without a recent comparison are skipped. | notify only | None |
| Monitoring probe failures (`probe_failures`) | Probe check | A [probe check](agent.md#probes) is failing: *scope* `any` matches `partial` (some locations fail, a regional problem) and `down` (every reporting location fails); `all` matches `down` only. At least *min failing locations* must fail (default 1). | notify only | None |
| High temperature (`host_temperature`) | Agent + sensor | A temperature sensor or GPU is at or above *max °C* (default 85). *Sensors* picks host sensors, GPUs or both; *only these sensors* limits it to labels as the agent reports them. | notify only | None |
| High swap usage (`host_swap`) | Agent | Swap (Windows: paging file) in use is at or above *max percent* (default 90). | notify only | None |
| High network throughput (`network_throughput`) | Agent + interface + direction | Traffic received or sent on an interface is at or above *min Mbit/s* (required). *Direction* and *only these interfaces* narrow it. | notify only | None |
| Network interface errors (`network_errors`) | Agent + interface + direction | Receive or transmit errors are at or above *min errors per minute* (default 1): the errors the agent counted in one report interval, scaled to a minute. | notify only | None |
| High container CPU (`container_cpu`) | Agent + container | A container's CPU is at or above *max percent* of one core (default 90, up to 10000: a container busy on four cores reports 400). | notify only | None |
| High container memory (`container_memory`) | Agent + container | A container's memory (`memory.current`, including file cache) is at or above *max MiB* (required). | notify only | None |

### Unusually many plays

Finds accounts that open titles faster than anyone watches them, such as a
script that indexes or downloads the library. Such attempts often last 0
seconds, so they are not [counted as plays](metrics.md#short-attempts), but
this rule counts them.

- **Limits.** The two presets alert above 200 videos in 24 hours (one every 7
  minutes, day and night) and above 60 in an hour. These are starting points
  based on what a person could watch, not measured from real servers. Both
  leave out music, because short tracks add up quickly.
- **What is counted.** Plays and play attempts known to Waywatch, read from
  its history once a minute. Media servers do not report other requests, such
  as browsing or API calls, so those cannot be counted.
- **Very short attempts** can begin and end between two updates of a server.
  Its own history has them: turn on the scheduled history import for the
  server ([imports.md](imports.md)). They then count after the next import, 15
  minutes by default.
- **Test now** shows the accounts over the limit within the window.

### Shared addresses

Two rules look at who else used an address. *Playing from a disabled
account's address* finds someone who was banned and returned with a new
account. *Many people on one address* finds several accounts behind one
connection. Neither proves anything: families, dormitories, mobile networks
and VPNs look the same.

- **Disable, do not delete.** Waywatch only knows that an account is banned
  when it is disabled on the media server. A deleted account looks like any
  other in the list.
- A returning person is only found when they play from an address the disabled
  account used. A new connection or a VPN hides them.
- Accounts linked to one person count once. IPv6 addresses are compared by
  /64, the network one home gets.
- Private addresses are left out. If your media server sits behind a reverse
  proxy and reports the proxy's address, these rules match nothing until it
  reports the real one.
- They need addresses stored in full (see [privacy.md](privacy.md)); addresses
  removed by a retention period no longer count.
- The uses are read every 5 minutes. A match names the accounts and never the
  address, which **Users → Shared addresses** shows ([users.md](users.md#shared-addresses)).

### Sharing score

The sharing score orders accounts for a person to look at. It is **not** a
verdict and not evidence of account sharing: VPNs, mobile networks, travel,
new phones and shared TVs all raise it. It is the sum of three capped parts,
so the highest value is 100:

| Part | Input | Points |
|---|---|---|
| Addresses | *A*: distinct IP addresses of the account's plays in the window | min(50, 10 x (*A* - 1)) |
| Devices | *D*: distinct devices of the account's plays in the window | min(20, 5 x (*D* - 1)) |
| Simultaneous | *S*: distinct addresses among the account's sessions streaming right now (paused included) | min(30, 15 x (*S* - 1)) |

A part is zero when its input is 0 or 1. The window is 5 minutes to 7 days
(default 7 days); the rule fires when the score reaches *alert from score*.
Every match shows its inputs and the points each part gave, for example
"3 addresses in the last 168h 00m = 20, 3 devices = 10, 2 addresses streaming
now = 15". With *combine linked accounts* the plays of every account linked to
the same person are scored together.

Notes that apply to the three sharing conditions:

- **Addresses stay private.** They are used only to count. They never appear
  in the activity log, in notifications or in test results, and IP exceptions
  still remove matching sessions first. Servers that do not report client
  addresses, and history whose addresses were anonymized or removed under the
  privacy settings, add nothing to the address parts.
- **Simultaneous streams from different addresses** are covered by
  *Concurrent addresses* above (live sessions only), and by the *Simultaneous*
  part of the score.
- **Memory.** The engine remembers every play it sees for 7 days (at most
  20,000, newest kept) and restores it from the recorded plays after a restart.
  This is only read while an enabled rule uses one of these conditions.
- **Replay** uses the plays recorded in the period, with the same window.
- Plays that ended before the window are not counted; plays still running are,
  whenever they started.

Message and stop act on **targets**:

- **Concurrent streams:** the newest sessions beyond the limit. The oldest
  sessions keep playing.
- **Server transcodes:** the newest transcoding sessions beyond the limit.
- **Stream resolution:** each matching session is its own subject. *Delivered* uses the output height the server reports; a transcode with no reported output height is unknown and never matches that measure, while a direct play delivers the source height. Plays whose server did not report any resolution are not counted in replay. To leave administrators out, name them under exceptions; there is no role-based exclusion. Presets are notify-only; message and stop need the usual opt-in.
- **New device:** a device is new when its server-reported device id was not in the inventory before, exactly as for the New device detected trigger. It matches while the device has a session within the window, once per device (the cooldown is per device). Sessions without a device id are never new.
- **Repeated transcoding:** the subject's sessions that are transcoding right
  now and match the reason filter. If none is live, only notify runs, and
  message and stop are recorded as skipped.

**Infrastructure conditions** read a cache of the latest sample each agent
reported and the current status of each probe check. The rules engine fills it
from the event hub (`agent.metrics`, `agent.status`, `probe.status`) on its
own goroutine, never blocking the hub, and reloads it from the database about
once a minute while an infrastructure rule is enabled, because the hub drops
events for slow subscribers and does not publish the state found at startup.

- **No data is not zero.** A value the agent does not report (a host without a
  GPU, a driver without encoder figures, a file system without byte counts)
  never matches. A sample older than three report intervals plus 15 s counts
  as no data, so an agent that stops reporting ends its episodes instead of
  holding them open; use the `agent_offline` notification trigger for that.
- Checks whose results are stale (`unknown`) or that are disabled never match.
- **Which hosts report what.** Temperatures: Linux hwmon and thermal zones,
  Windows ACPI thermal zones (often not the CPU sensor), NVIDIA and AMD GPUs;
  not macOS or most virtual machines. Swap: Linux, Windows (percentage only);
  not macOS. Network: Linux and Windows; not macOS. Containers: Linux with
  cgroup v2 only. See [agent.md](agent.md#host-metrics-by-platform) and
  [notifications.md](notifications.md#infrastructure-alerts).
- **Network counters.** The agent computes rates from cumulative counters.
  An interval in which a counter went backwards (reset, interface
  re-created) and the first interval after an agent restart have no value,
  so they never match and never look like a spike.
- **Container state** (`container_state`: stopped, restarting, unhealthy) is
  listed as unavailable: the agent reads cgroup files and does not use the
  Docker or Podman API.
- They can only notify. Message and stop act on playback sessions and do not
  apply.
- **Routing:** agents and checks can be linked to a media server. A rule
  limited to servers only matches agents and checks linked to one of them;
  unlinked ones only match rules for all servers. The activity log and the
  notification carry the linked server, or none.
- Hold time works as for live conditions: the condition must hold at every
  evaluation (every 15 s and on each session snapshot) for the hold time.
- Test now evaluates the stored state (the newest sample of every agent and
  the current status of every check). Replay is not available.
- **`cdn_degraded`** reads the recent comparisons of every endpoint group,
  kept from the internal `cdn.comparison` event and reloaded from the
  database at most every 5 minutes while such a rule is enabled. Groups whose
  newest comparison is older than three schedule intervals (one day without
  a schedule) are skipped. Test now evaluates the comparisons of the last two
  days. Details: [cdn.md](cdn.md#degradation).

### Filters and exceptions

Session conditions accept these **filters**: servers (or all servers,
including ones added later), users, client apps, devices, libraries and item
types. Server conditions accept the server filter only. Host conditions accept
servers and agents (`agent_ids`); probe failures accept servers and probe
checks (`check_ids`). Unknown agent and check ids are rejected. An empty list
means all, including ones added later. Values are matched
case-insensitively. Library filters use `<server id>:<library id>`. A session
whose library is unknown never matches a library filter.

**Exceptions** exclude sessions entirely: users, devices, client apps, and IP
addresses or CIDR ranges. IP exceptions only work where the server reports
client addresses.

### Hold and cooldown

- **Hold for:** the condition must stay true this long before the rule fires.
  It is available for conditions measured on live state.
- **Episodes:** a rule fires once per episode. While the condition stays true
  for the same subject (a user, person or server), it does not fire again.
  The episode ends when the condition clears.
- **Cooldown:** after firing for a subject, the rule does not fire for that
  subject again until the cooldown has passed, even in a new episode. A match
  suppressed by the cooldown is logged once per episode with status
  `cooldown`.
- Editing a rule resets its open episodes.

### Restarts

Open episodes and cooldowns are stored in the `alert_state` table (migration
0018), written only when they change; the last match of a long episode is
saved at most every 10 minutes, and everything is saved on a clean stop.
After a restart:

- **Cooldowns** continue; a rule does not fire for a subject sooner than its
  cooldown allows.
- **Episodes that already fired** stay fired while the subject keeps
  matching, so a restart does not fire the rule again. A restored episode
  whose subject does not match again within 16 minutes of the start ends
  (agents report up to every 5 minutes, and their data needs time to
  arrive).
- **Holds that had not fired** continue only if the subject matches again
  within 2 minutes of the last match stored before the stop. Otherwise the
  hold starts again, because Waywatch cannot know whether the condition held
  while it was stopped.
- Episodes of deleted rules and of earlier versions of edited rules are
  dropped. Rows of deleted rules, agents, probe checks and servers are pruned
  every hour.
- A server that was offline before the restart stays offline: its first
  failed poll afterwards (status `degraded`) does not end the outage.

## Actions

| Action | What it does |
|---|---|
| Notify | Delivers an *Automated rule matched* notification to the chosen channels through the notification engine. Channel quiet hours apply unless the rule bypasses them. |
| Message the viewer | Shows a header and text on each target session. Placeholders: `{user}`, `{count}`, `{limit}`, `{rule}`. Needs enforcement. |
| Stop the stream | Stops each target session. Optional text is sent as a message just before stopping, where messages are supported. Needs enforcement. |

The notification engine also exposes the **`rule_matched`** trigger. A
notification rule on that trigger also receives each notification an automated
rule sends, so it can route it with its own channels and templates. Its fields
include `RuleName`, `ConditionName`, `Subject`, `Summary`, `Value`,
`Threshold`, `Unit`, `ActionsText` and `Sessions`. Only rules with a Notify
action send these notifications, and dry-run matches never notify.

Notifications go into a bounded intake, and enforcement actions go into a
bounded queue that a single worker drains. If either is full, the action is
recorded as failed or skipped rather than blocking. The rules engine runs on
its own goroutine and never blocks the event hub.

## Rule templates

The **From a template** button on the Rules page opens a library of built-in
presets. A template is read-only: choosing one fills in the editor with a
condition, thresholds and a plain-language description, and you change what you
like before saving. Nothing is created until you save, and the saved rule
follows every normal safety step (it starts in dry-run mode).

Every template is **notify-only**: it has no message or stop action and
enforcement is off. Where the condition could also message viewers or stop
streams you can add that action yourself, which then needs the opt-in described
under *Safety model*. Templates carry no notification channels, because a notify
action cannot be saved without one; pick the channels in the editor. The
catalog (`GET /api/v1/rules/catalog`) lists them under `templates`, each as an
id, name, category (`sharing`, `playback`, `server`), description, notes and a
rule body in the same shape as `POST /api/v1/rules`.

| Template | Condition | Starting values |
|---|---|---|
| Alert on account sharing signals | `sharing_score` | score 60, 7 days |
| Alert on many IP addresses for one account | `distinct_addresses` | more than 3 in 24 h |
| Alert when a new account plays from a disabled account's address | `disabled_address` | accounts first seen in the last 30 days, disabled account's plays in the last 180 days |
| Alert on many people behind one address | `shared_address` | more than 4 people in 30 days |
| Alert on simultaneous streams from different addresses | `concurrent_addresses` | more than 1, hold 2 min |
| Alert when an account uses many devices | `distinct_devices` | more than 5 in 7 days |
| Limit concurrent streams per user | `concurrent_streams` | more than 2, hold 2 min, user `admin` excepted (change it) |
| Alert on repeated transcoding by one user | `repeated_transcoding` | 3 plays in 60 min |
| Alert on 4K transcodes | `stream_resolution` | source height 2000 or more, transcodes only, hold 30 s |
| Alert on 4K transcodes, except admins | `stream_resolution` | as above, user `admin` excepted (change it) |
| Alert on a new device | `new_device` | first seen within 60 min |
| Alert when a server transcodes too much | `server_transcodes` | more than 3, hold 2 min |
| Alert when a server's bandwidth is exhausted | `server_bandwidth` | above 100 Mbit/s, hold 2 min |
| Alert when a server is offline | `server_offline` | 10 min |

For more than one device or resolution at a time, create one rule per case. Tests: every template is validated against the real rule schema, must be notify-only, and is run through test now and replay in `internal/rules/templates_test.go`.

## Testing a rule

The editor's test panel uses the unsaved form. Tests never notify or act on
viewers.

- **Against current sessions** (`mode: "now"`) evaluates the live sessions
  once, without hold or cooldown, and shows what each action would do and
  why.
- **Replay** (`mode: "replay"`, `days` 1 to 30) sweeps the recorded history
  for that period, applying hold, episodes and cooldown, and lists when the
  rule would have fired. Replays are bounded at 50,000 plays (or 500,000
  reachability checks) and 500 listed results. A note is shown when a limit is
  reached. Replay approximations:
  - Plays shorter than the minimum recorded length are not in history.
  - A play's method is its last recorded method.
  - Servers are treated as online during session replays.
  - Times between reachability checks are approximate.

Tests need `rules.manage` and are rate-limited to 20 a minute per account.

## Activity log

Every match is written to the activity log with its status:

| Status | Meaning |
|---|---|
| `triggered` | The rule was live and its actions ran or were queued. |
| `dry_run` | The rule is in dry-run mode. The log records what would have happened. |
| `cooldown` | The rule matched but was inside its cooldown for this subject. |

Each entry lists the matched sessions (no IP addresses) and one result per
action: `done`, `queued`, `would`, `skipped` or `failed`, with a reason.
Entries are kept for **30 days** by default and the log is capped at
**20,000 entries**. The period is the **Rule activity log** retention policy
(Settings → Privacy & data retention), pruned by the daily retention job;
the cap is applied hourly. Deleting a rule keeps its log entries. Accounts limited
to specific servers only see entries for their servers.

## Permissions

| Permission | Allows |
|---|---|
| `rules.view` | See rules, the catalog and the activity log. The built-in *operator* role gets it. |
| `rules.manage` | Create, change, delete and test rules. Accounts limited to specific servers cannot, because a rule can watch every server. |
| `streams.message` / `streams.terminate` | Needed in addition to save a rule with enforcement and message or stop. |
| `settings.manage` | Change the global enforcement switches. |

## API

| Method and path | Permission | Purpose |
|---|---|---|
| `GET /api/v1/rules/catalog` | `rules.view` | Conditions (parameters, filters, exceptions, allowed actions, replay notes), per-server message and stop support, the global switches, the replay limit. For accounts with `rules.manage`, `notifications.manage` or `infrastructure.manage`, also `agents` and `checks` (id, name, location or kind, linked server) to limit infrastructure rules to; server-restricted accounts only see those linked to their servers. |
| `GET /api/v1/rules` | `rules.view` | List rules. |
| `POST /api/v1/rules` | `rules.manage` | Create a rule. `dry_run` defaults to `true` and `enforce` to `false`. |
| `GET /api/v1/rules/{id}` | `rules.view` | One rule. |
| `PATCH /api/v1/rules/{id}` | `rules.manage` | Replace a rule. |
| `DELETE /api/v1/rules/{id}` | `rules.manage` | Delete a rule (log entries are kept). |
| `POST /api/v1/rules/test` | `rules.manage` | `{rule, mode: "now" \| "replay", days}` returns matches and planned actions without acting. |
| `GET /api/v1/rules/log` | `rules.view` | Activity log, newest first. Query: `rule_id`, `status`, `before` (id cursor), `limit` (at most 200). |
| `GET /api/v1/rules/settings` | `rules.view` or `settings.manage` | The global switches. |
| `PATCH /api/v1/rules/settings` | `settings.manage` | `{allow_messages, allow_stops, confirm}`. Turning a switch on needs `confirm: true`. |

A rule body looks like this:

```json
{
  "name": "Two streams per person",
  "condition": "concurrent_streams",
  "params": { "max_streams": 2, "include_paused": true, "across_linked": true },
  "filters": { "server_ids": null, "item_types": ["movie", "episode"] },
  "exceptions": { "users": ["admin"], "ip_ranges": ["192.168.0.0/16"] },
  "actions": [
    { "kind": "notify", "channel_ids": [1] },
    { "kind": "message", "text": "{user}, this account is limited to {limit} streams." }
  ],
  "hold_seconds": 120,
  "cooldown_seconds": 1800,
  "dry_run": true,
  "enforce": false
}
```

## Adding a condition

Conditions are registered in `internal/rules` with `Register(ConditionDef{…})`
from an `init` function. A definition declares:

- its parameters (typed, with limits and defaults);
- the filters and exceptions it accepts;
- the actions it allows;
- whether it supports hold;
- whether it is an observation;
- an optional `Check(params) error` for rules across parameters;
- a pure `Evaluate(rule, world) []Match` function;
- `Recent: true` when it looks back over a window of plays: the engine then
  fills `World.Recent` (plays seen in the last 7 days) and replay supplies the
  plays started within the rule's `window_minutes`.

`World` holds the live sessions, server states, recent transcodes, linked
people, and the infrastructure cache (`Hosts`, `Probes`). Registering an
available definition replaces an unavailable placeholder of the same kind, so
a module that feeds new data into `World` can take over a listed condition.
Registering the same kind twice otherwise panics, and so does an observation
that allows message or stop.
