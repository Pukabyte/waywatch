# Users, linked people, labels and groups

The **Users** page lists the accounts on your media servers. Each account
belongs to one server. Waywatch can also:

- **link** accounts on different servers to one **person**, so their activity
  can be seen together;
- tag accounts with **labels** and put them in **groups**, to filter the users
  list and history;
- **enable or disable** an account on its media server, where the server's API
  allows it.

## Linked people

A person is a name (and optional notes) with any number of media server
accounts linked to it, on any server and any platform. An account belongs to
at most one person.

Linking is always an explicit administrator action. Waywatch never links
accounts by itself, not even when the names match.

### Linking accounts

- On a user's page, **Link to person…** links that account to an existing
  person or to a new one.
- On **Users → People**, **New person** creates a person, and **Link account**
  adds any account that is not linked yet (search by name).
- **Unlink** removes one account from a person. **Delete** removes the person
  and unlinks all its accounts.

Unlinking or deleting a person never deletes an account, a play or any
history.

### Suggestions

The People page lists **suggestions**: accounts with the same name (ignoring
case and surrounding spaces) on different servers, where at least one of them
is not linked yet. A suggestion is only a hint; a matching name is not proof
that two accounts belong to the same person. Nothing changes until you
confirm it, and the confirmation names every account that will be linked.

- If some of the accounts already belong to one person, confirming adds the
  others to that person.
- Names shared by accounts of two different people are not suggested: an
  administrator has already separated them.
- At most 50 suggestions are shown. A suggestion you do not want stays in the
  list; there is no dismissal yet.

E-mail addresses are not used. Jellyfin and Emby do not report them to
Waywatch; Silo does, but Waywatch does not store them.

### What linking changes

| Where | Effect |
| --- | --- |
| User page | A **Linked person** card shows the other linked accounts and **combined** plays and watch time over all linked accounts, labelled as combined |
| People page | Each person with combined plays, watch time and last activity |
| Users list | **Group by person** groups the current page by person; the **Linked to a person** filter shows linked or unlinked accounts |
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
| Enable or disable an account on its server | `users.manage` | Allowed for accounts on servers in the caller's scope |

`users.manage` is part of the built-in **admin** role only.

## Audit log

Every change is recorded in the audit log (**Settings → Audit log**):
`person.created`, `person.updated`, `person.deleted`, `person.linked` and
`person.unlinked` (one entry per account, including the accounts unlinked when
a person is deleted), `label.created`, `label.updated`, `label.deleted`,
`media_user.labels_set` (with the labels before and after),
`media_user.disabled` and `media_user.enabled`.

## API

| Method and path | Permission |
| --- | --- |
| `GET /api/v1/people` | `users.view` |
| `POST /api/v1/people` (`name`, `notes`, `user_ids`) | `users.manage`, unscoped |
| `GET /api/v1/people/suggestions` | `users.manage`, unscoped |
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
| `POST /api/v1/users/{id}/disable`, `POST /api/v1/users/{id}/enable` (`confirm: true`) | `users.manage`, server in scope |

`GET /api/v1/users` also accepts `person_id`, `label_id` and `linked=0|1`, and
each user carries `person_id`, `person_name` and `labels`.
`GET /api/v1/users/{id}` adds `person` (as the caller may see it) and
`management` (`available`, and `reason` when it is not). Linking an account
that already belongs to another person answers `409 already_linked`.
