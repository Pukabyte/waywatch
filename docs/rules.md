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
as proof of account sharing, and no condition claims to detect sharing.

## Conditions

| Condition | Subject | Fires when | Actions | Replay |
|---|---|---|---|---|
| Too many concurrent streams (`concurrent_streams`) | User, or linked person | A user has more than *max streams* sessions. Paused sessions count unless excluded. With *combine linked accounts*, the sessions of every media account linked to the same person are counted together across servers. | notify, message, stop | Recorded plays |
| Too many transcodes on a server (`server_transcodes`) | Server | More than *max transcodes* sessions are transcoding. | notify, message, stop | Recorded plays (final method) |
| Streaming bandwidth above a limit (`server_bandwidth`) | Server | The summed bitrate of playing sessions is above *max Mbit/s*. This uses the bitrate the server reports, which is an estimate, not a measurement. | notify | Recorded plays |
| Repeated transcoding (`repeated_transcoding`) | User, or user + client app | At least *N* transcoded plays happen within the window (at most 24 h), optionally only for the given transcode reasons. | notify, message, stop | Recorded plays |
| Server offline for too long (`server_offline`) | Server | Waywatch has not reached the server for *X* minutes. A server counts as offline after two failed polls in a row. | notify | Recorded reachability checks |
| Concurrent addresses (`concurrent_addresses`) | User, or linked person | A user's simultaneous sessions come from more distinct IP addresses than allowed. **Observation for review only.** VPNs, mobile networks, carrier NAT and travel all produce the same pattern. Addresses are never written to the activity log or to notifications, only their number. | notify only | Recorded plays with addresses |

Message and stop act on **targets**:

- **Concurrent streams:** the newest sessions beyond the limit. The oldest
  sessions keep playing.
- **Server transcodes:** the newest transcoding sessions beyond the limit.
- **Repeated transcoding:** the subject's sessions that are transcoding right
  now and match the reason filter. If none is live, only notify runs, and
  message and stop are recorded as skipped.

The registry also lists conditions that need data the rules engine does not
receive yet. These are host CPU, host memory, disk space and probe failures.
They are shown as unavailable, with the reason, and cannot be chosen.

### Filters and exceptions

Session conditions accept these **filters**: servers (or all servers,
including ones added later), users, client apps, devices, libraries and item
types. Server conditions accept the server filter only. Values are matched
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
| `GET /api/v1/rules/catalog` | `rules.view` | Conditions (parameters, filters, exceptions, allowed actions, replay notes), per-server message and stop support, the global switches, the replay limit. |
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
- a pure `Evaluate(rule, world) []Match` function.

Registering an available definition replaces an unavailable placeholder of
the same kind. A host metrics or probe module can therefore take over
`host_cpu`, `disk_space` or `probe_failures` once it feeds its data into the
rules engine's `World`. Registering the same kind twice otherwise panics, and
so does an observation that allows message or stop.
