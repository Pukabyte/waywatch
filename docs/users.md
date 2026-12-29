# Users, linked people, labels and groups

The **Users** page lists **one row per person**. Each account belongs to one
server; accounts with the same name on different servers are linked to one
**person** automatically (see below), so a viewer who uses Jellyfin, Emby and
Plex appears once, with a badge for each platform. Accounts that are not linked
to anyone have a row of their own, and **Show every account** switches to the
account-level table. Waywatch can also:

- **link** accounts on different servers to one **person** by hand, so their
  activity can be seen together;
- tag accounts with **labels** and put them in **groups**, to filter the users
  list and history;
- **enable or disable** an account on its media server, where the server's API
  allows it.

Select a column header to sort by name, plays, watch time or last activity,
and again to reverse the order. The sort covers every page of the list and is
kept in the page address.

## Linked people

A person is a name (and optional notes) with any number of media server
accounts linked to it, on any server and any platform. An account belongs to
at most one person.

### Automatic linking

By default Waywatch links accounts by itself when the **same name** is used on
**different servers**. The comparison ignores case and surrounding spaces and
uses nothing else (no e-mail address, no IP address). A matching name is not
proof of the same person, so automatic links are marked as such and can be
undone. It runs after each account sync of a server (every six hours and when a
server reconnects), and once at start-up for accounts that already exist. When
a name matches accounts on two servers a person is created, named after the
first account (rename it any time); when some of the accounts already belong
to one person, the others are added to it.

The rules that keep it safe:

- Two accounts of the **same server** are never put in one person
  automatically. If a server has two accounts with the same name (for example
  `Sam` and `sam`), that name is left alone.
- A link an administrator made is never moved or removed. A name whose
  accounts belong to **two different people** is left alone, because an
  administrator separated them.
- An account that was **unlinked** (or that belonged to a person that was
  deleted) is never linked automatically again. Linking it by hand lifts that.
- A person holds at most 50 accounts; a name that would exceed it is skipped.

Turn it off under **Settings → People & contacts** (administrators without a
server restriction; on by default). Turning it off keeps existing links;
turning it on links matching accounts right away. Each automatic link is
recorded in the audit log as `person.auto_created` and `person.auto_linked`
(actor `system`), and a change of the setting as `people.settings_updated`.

Unlinking, renaming and deleting people remain explicit administrator actions.

### Linking accounts

- On a user's page, **Link to person…** links that account to an existing
  person or a new one. Type part of the person's name or of any account linked
  to them; the closest match comes first, and a small typo is forgiven when
  nothing matches exactly. Before you type, people with a name like the
  account's are offered: `kkwok-trial-3068` suggests `kkwok`.
- On **Users → People**, **New person** creates a person, and **Link account**
  adds any account that is not linked yet (search by name).
- **Unlink** removes one account from a person. **Delete** removes the person
  and unlinks all its accounts.

Unlinking or deleting a person never deletes an account, a play or any
history.

### Person page

Selecting a person in the users list opens their page (`/users/person/{id}`),
which combines every linked account you may see:

- total time watched, plays, completed and transcoded share, last seen and
  first play;
- a per-server breakdown (watch time, plays and last activity, and the account
  used on each server);
- devices and clients used, and what they watch (by item type);
- favourite genres, taken from the library catalogue ([library.md](library.md)).
  Only plays that match a catalogued item (or its series) with genres count,
  and the page says what share that is. Plays are matched by item id on the
  same server; this is tested with fixtures and not yet verified against live
  servers;
- the 25 most recent plays across all accounts, and **Combined history**.

An account restricted to some servers sees only the accounts, totals and plays
on those servers, as everywhere else.

The page also has the [IP addresses](#ip-addresses) of all those accounts.

### Suggestions

The People page lists **suggestions**: accounts with the same name (ignoring
case and surrounding spaces) on different servers, where at least one of them
is not linked yet. With automatic linking on, what remains is mostly accounts
that were unlinked on purpose, or everything while the setting is off. A suggestion is only a hint; a matching name is not proof
that two accounts belong to the same person. Nothing changes until you
confirm it, and the confirmation names every account that will be linked.

- If some of the accounts already belong to one person, confirming adds the
  others to that person.
- Names shared by accounts of two different people are not suggested: an
  administrator has already separated them.
- At most 50 suggestions are shown. A suggestion you do not want stays in the
  list; there is no dismissal yet.

E-mail addresses are never used to suggest or link accounts, also when
Waywatch knows them (see [Contact details](#contact-details)).

### What linking changes

| Where | Effect |
| --- | --- |
| User page | A **Linked person** card shows the other linked accounts and **combined** plays and watch time over all linked accounts, labelled as combined |
| People page | Each person with combined plays, watch time and last activity |
| Users list | One row per person with a badge for each platform; **Show every account** is the account-level table, with **Group by person** and the **Linked to a person** filter |
| History | **History** on a person (or `person_id=` in the API) shows the plays of every linked account |
| Automated rules | The *combine linked accounts* option of the concurrent streams and concurrent addresses rules counts linked accounts together ([rules.md](rules.md)) |
| Statistics | Unchanged: statistics count accounts. **Unique users** counts accounts, not people ([metrics.md](metrics.md)) |

Statistics pages cannot yet be filtered by person or label.

## Labels and groups

On **Users → Labels and groups**, administrators create:

- **labels**: free tags; an account can have any number;
- **groups**: an account is in at most one group (for example *Family*,
  *Friends*, *Guests*).

Each has a name (unique, ignoring case), an optional colour from a fixed
palette and an optional description. Assign them on a user's page with
**Labels…**.

The users list can be filtered by a label or group, and history can be
filtered by one (`label_id=` in the API; the **History** link on the Labels
page). Deleting a label or group removes it from every account; nothing else
changes.

At most 200 labels and groups exist in total and an account carries at most
50, so these tables cannot grow without bound and have no retention policy.

## Opening a profile

A viewer's name opens their profile (`/users/{id}`) wherever Waywatch shows it
with a play: Top users on the dashboard and in Analytics, Now Playing, Recently
watched, Live Activity and its event list, History and Devices. A name is plain
text for accounts without `users.view`, and for viewers a media server reported
without an account.

## Profiles inside an account

Silo accounts can hold several household profiles. Waywatch shows the profile a
play was started from after the account's name, as in `bob (Kids)`, in Now
Playing, Live Activity, History and the history export. Statistics and people
still count accounts. Plays recorded live before this was added have no profile;
imported Silo history keeps the one it came with.

On Plex, each Plex Home user is an account of its own, so it already appears as
the viewer. Emby and Jellyfin have no profiles inside an account.

## Contact details

**Contact details…** on a user's page holds an email address and, when WHMCS is
set up, a WHMCS client ID. Neither is sent to the media server.

### Email addresses

An address can be typed on each user's page. Waywatch can also read them from
the media servers: turn on **Settings → People & contacts → Read email addresses
from the media servers**. It is off by default. Turning it on reads every
connected server at once and names the ones that failed; after that it repeats
with the account sync (every six hours and when a server reconnects).

| Server | Where addresses come from |
| --- | --- |
| Silo | `GET /api/v2/admin/users` on the server |
| Plex | **plex.tv**, not your server, which does not know them: `GET /api/users` (people you share with) and `GET /users/account` (you), sent with the server's token over a connection that always checks certificates. These are the requests Tautulli uses; Plex does not document them. Managed home users have no address |
| Emby | Only accounts linked to Emby Connect, and only when the linked name is an address |
| Jellyfin | None. Jellyfin has no email field, so type them |

> [!note] Verification
> Tested with fixtures only. Not yet verified against plex.tv, Emby Connect or
> a live Silo server.

A typed address is never replaced by one from a server. Turning the switch off
deletes the addresses that were read and keeps typed ones. **Forget user…**
deletes the address of that account; while the switch is on, the next sync reads
it again.

Only accounts with `users.manage` see addresses, and only they can find a user by
address in the search of the Users page. For everyone else the API returns none.

### WHMCS clients

Enter the address of your WHMCS admin area under **Settings → People &
contacts**, for example `https://billing.example.com/admin` (use your own folder
if you renamed `admin`). Then:

- give an account its client ID with **Contact details…**, for that account or
  for all linked accounts of the person;
- **WHMCS client …** on the user's or person's page opens that client in WHMCS;
- searching the Users page for a client ID finds its accounts.

Waywatch only builds the link and never contacts WHMCS, so it needs no API
credentials and stores nothing but the number. The link is
`{admin address}/clientssummary.php?userid={id}`. If your client pages have
another address, or you use other billing software, enter the full address with
`{id}` where the client ID belongs. Clear the address to hide everything about
WHMCS; client IDs are kept.

## IP addresses

The page of a user or person lists the IP addresses they played from, most
recently used first: plays, first and last use, and the device of the latest
play. With [geolocation](privacy.md#geolocation-optional) on, it also shows the
place. The list is built from the plays in Waywatch's history, including
imported ones that have an address, so it goes back as far as they do. A
sign-in without a play is not listed.

Accounts without `users.view_ip` see no list, or only networks, as set under
**Settings → Privacy** ([privacy.md](privacy.md#ip-addresses)). What is not
stored, or was cleared by the IP retention period, is not listed.

### Shared addresses

**Users → Shared addresses** lists the public IP addresses that more than one
person played from in the chosen period, with their accounts. Addresses used
by both a disabled and an enabled account come first: that can be someone who
was banned and came back, but also a family member. The page of a user or
person has the same information for all time under **Other accounts on the
same addresses**.

Accounts linked to one person count as one, IPv6 addresses are combined by
/64, private addresses are left out, and [short attempts](metrics.md#short-attempts)
count as use. Both need the `users.view_ip` permission. For a notification, see
[rules.md](rules.md#shared-addresses).

## Enabling and disabling accounts on the server

A user's page has an **Account on *server*** card. Where available,
**Disable account…** and **Enable account…** change the account on the media
server itself: a disabled account cannot sign in. Both ask for confirmation,
need the `users.manage` permission and are recorded in the audit log. Nothing
is ever disabled automatically. History in Waywatch is kept.

| Server | Support |
| --- | --- |
| Jellyfin | Yes. `POST /Users/{userId}/Policy` replaces the whole policy, so Waywatch reads the policy with `GET /Users/{userId}`, changes only `IsDisabled` and posts every other field back unchanged. Jellyfin refuses to disable administrators and the last enabled user; disabling ends the user's sessions. Source: Jellyfin OpenAPI (`UpdateUserPolicy`) and `UserController.cs`, see [research/jellyfin-api.md](research/jellyfin-api.md) section 8.2 |
| Emby | Yes, when the API key has administrator access (detected). Same read-modify-write of the full `UserPolicy` through `POST /Users/{Id}/Policy`. Source: Emby REST API reference, `postUsersByIdPolicy`, see [research/emby-api.md](research/emby-api.md) |
| Silo | No. Silo's published API documents reading accounts (`/api/v2/admin/users`) but no endpoint to enable or disable one ([research/silo-api.md](research/silo-api.md)) |

Waywatch never disables an administrator account on any server. Where the
action is not possible, the card says why instead of showing a button.

> [!note] Verification
> Enabling and disabling were verified on 2026-12-18 against **Jellyfin
> 12.4.0**, **Jellyfin 10.11.11** and **Emby 4.10.3.0**, through a running
> Waywatch and directly through the adapters. On each server:
>
> - a disabled account's sign-in was refused (403), and access tokens it
>   already had stopped working (401); after enabling, it could sign in
>   again;
> - the user's policy was compared field by field before and after (42
>   fields on Jellyfin, 46 on Emby, including non-default values such as
>   blocked tags, a session limit and a bitrate limit): only `IsDisabled`
>   changed, and after enabling the policy was identical to the original;
> - an administrator was refused, a request without `confirm: true` was
>   refused, and an account without `users.manage` got 403;
> - both changes were in the audit log.
>
> The full-policy round trip is needed: Emby 4.10.3 resets every field a
> partial policy leaves out, and Jellyfin rejects a partial policy. See
> [research/live-verification.md](research/live-verification.md#second-run-2026-12-18).
> Other versions (Emby 4.8 and 4.9) are not verified.

The status shown is the one the server last reported; Waywatch refreshes the
account list from each server every six hours and when the server reconnects.

## Who can do what

| Action | Permission | Server scope |
| --- | --- | --- |
| See people, labels and groups | `users.view` | An account limited to some servers sees only the accounts on those servers. A person with no account there does not appear, and combined totals cover only the visible accounts, so it cannot tell that a person has accounts elsewhere. Label member counts also count only visible accounts |
| Create, rename, link, unlink and delete people; see suggestions | `users.manage` | Accounts limited to specific servers are refused: a person spans every server |
| Create, change, delete and assign labels and groups | `users.manage` | Accounts limited to specific servers are refused: labels and groups span every server |
| Set an account's email address or WHMCS client ID | `users.manage` | Allowed for accounts on servers in the caller's scope; setting all linked accounts at once, and the settings, need an account without a server restriction |
| Enable or disable an account on its server | `users.manage` | Allowed for accounts on servers in the caller's scope |

`users.manage` is part of the built-in **admin** role only.

## Audit log

Every change is recorded in the audit log (**Settings → Audit log**):
`person.created`, `person.auto_created`, `person.auto_linked`, `people.settings_updated`, `person.updated`, `person.deleted`, `person.linked` and
`person.unlinked` (one entry per account, including the accounts unlinked when
a person is deleted), `label.created`, `label.updated`, `label.deleted`,
`media_user.labels_set` (with the labels before and after),
`media_user.email_set` (without the address), `media_user.whmcs_set`,
`whmcs.settings_updated`, `media_user.disabled` and `media_user.enabled`.

## API

| Method and path | Permission |
| --- | --- |
| `GET /api/v1/people` (`q`, `limit`, `offset`; without them everyone) | `users.view` |
| `POST /api/v1/people` (`name`, `notes`, `user_ids`) | `users.manage`, unscoped |
| `GET /api/v1/people/suggestions` | `users.manage`, unscoped |
| `GET /api/v1/people/directory` (`server_id`, `q`, `label_id`, `sort`, `limit`, `offset`): one entry per person plus one per unlinked account | `users.view` |
| `GET /api/v1/people/{id}/profile`: combined totals, servers, devices, clients, types, genres and recent plays | `users.view` |
| `GET /api/v1/people/settings`, `PUT /api/v1/people/settings` (`auto_link`, `server_emails`) | `users.view`; `users.manage`, unscoped |
| `GET /api/v1/people/{id}` | `users.view` |
| `PATCH /api/v1/people/{id}` (`name`, `notes`) | `users.manage`, unscoped |
| `DELETE /api/v1/people/{id}` | `users.manage`, unscoped |
| `POST /api/v1/people/{id}/accounts` (`user_id`) | `users.manage`, unscoped |
| `DELETE /api/v1/people/{id}/accounts/{user}` | `users.manage`, unscoped |
| `GET /api/v1/labels` | `users.view` |
| `POST /api/v1/labels` (`name`, `kind`: `label` or `group`, `color`: `#rrggbb` or empty, `description`) | `users.manage`, unscoped |
| `PATCH /api/v1/labels/{id}` | `users.manage`, unscoped |
| `DELETE /api/v1/labels/{id}` | `users.manage`, unscoped |
| `PUT /api/v1/users/{id}/labels` (`label_ids`) | `users.manage`, unscoped |
| `PUT /api/v1/users/{id}/email` (`email`) | `users.manage`, server in scope |
| `PUT /api/v1/users/{id}/whmcs` (`client_id`, `all_linked`) | `users.manage`, server in scope |
| `GET /api/v1/whmcs/settings`, `PUT /api/v1/whmcs/settings` (`admin_url`) | `users.manage`; `PUT` unscoped |
| `POST /api/v1/users/{id}/disable`, `POST /api/v1/users/{id}/enable` (`confirm: true`) | `users.manage`, server in scope |

`GET /api/v1/users` also accepts `person_id`, `label_id`, `linked=0|1` and
`sort` (`activity`, `plays`, `watched`, `name` or `first_seen`, with `_asc` or
`_desc`, or `match` for the closest to `q` first), and
each user carries `person_id`, `person_name` and `labels`.
`GET /api/v1/users/{id}` adds `person` (as the caller may see it) and
`management` (`available`, and `reason` when it is not). Linking an account
that already belongs to another person answers `409 already_linked`.
