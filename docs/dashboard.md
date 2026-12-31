# Overview dashboard

The Overview page is a grid of widgets that every Waywatch account can arrange
for itself. Layouts are stored on the server per account, so they follow the
account to every browser and device.

## Editing

Select **Customize** on the Overview. In edit mode you can:

- **Add** a widget from the catalog. Only widgets your account has permission
  to see are offered. The same widget can be added more than once, for example
  "Top media" once for movies and once for shows.
- **Remove** a widget.
- **Reorder** widgets:
  - drag a widget by its handle with a mouse, pen or finger;
  - focus the handle and press the arrow keys (Home and End move to the
    first and last place);
  - use the **Move earlier** and **Move later** buttons.

  Press Escape during a drag to put the widget back.
- **Resize** a widget to any of the sizes it supports.
- Change its **settings**, where it has any: period, server, rows, kind of
  media, metric.

Nothing is stored until you select **Save**. **Cancel** discards the changes.
**Reset to default** removes your own layout; you then see the default again.

While editing, widget content is inert (its links and buttons cannot be
used), so the keyboard moves only between the editing controls. Moves,
removals and additions are announced to screen readers.

## Sizes and phones

| Size       | Wide screens (4 columns) | Tablets (2 columns) | Phones |
| ---------- | ------------------------ | ------------------- | ------ |
| Small      | 1 column                 | 1 column            | full width |
| Medium     | 2 columns                | 2 columns           | full width |
| Large      | 3 columns                | 2 columns           | full width |
| Full width | 4 columns                | 2 columns           | full width |

Widgets keep their order on every screen size; on phones two small
figures next to each other share a row and everything else stacks in one column.
Editing works by touch: the handle can be dragged, and the move
buttons are an alternative to dragging.

## Widgets

| Widget              | Needs permission        | Sizes          | Settings                         |
| ------------------- | ----------------------- | -------------- | -------------------------------- |
| Active streams      | `activity.view`         | S, M           | server                           |
| Unique viewers      | `activity.view`         | S, M           | server                           |
| Playback methods    | `activity.view`         | S, M, L        | server                           |
| Bandwidth           | `activity.view`         | S, M           | server                           |
| Playing now         | `activity.view`         | M, L, Full     | server, rows                     |
| Stream slots        | `activity.view`, `servers.view` | M, L, Full | server, rows                  |
| Playback events     | `activity.view`         | S, M, L        | server, rows                     |
| Server status       | `servers.view`          | S, M, L        |                                  |
| Recently watched    | `history.view`          | S, M, L, Full  | server, rows                     |
| Plays per day       | `stats.view`            | M, L, Full     | server, period, plays/watch time |
| Top media           | `stats.view`            | S, M, L        | server, period, movies/shows, rows |
| Top users           | `stats.view`            | S, M, L        | server, period, rows             |
| Transcode vs direct | `stats.view`            | S, M, L        | server, period                   |
| Open incidents      | `incidents.view`        | S, M, L, Full  | server, rows                     |
| Uptime              | `incidents.view`        | S, M, L, Full  | server, period                   |
| Monitored hosts     | `infrastructure.manage` | S, M, L, Full  |                                  |
| Integrations        | `integrations.view`     | S, M, L        |                                  |
| Notifications       | `notifications.view`    | S, M, L        | all/unread, rows                 |

A widget whose permission the account lacks is not shown and loads nothing.
It stays in the saved layout, in its place, so it reappears if the
permission is granted later.

**Server:** by default a widget follows the server filter at the top of the
page. A widget can instead be fixed to one server; the widget then says which.
If that server is deleted, the widget follows the page filter again.

**Playback events** lists plays starting, pausing and stopping while the page
is open; it does not load past events.

## Data and refreshing

Widgets reuse the existing API endpoints and the live event stream:

- Live widgets read the shared live stream (the same one Live Activity uses)
  and make no requests of their own.
- Widgets that need the same resource share one request: two "Recently
  watched" widgets on the same server load history once, and every Uptime
  widget shares one uptime request.
- Nothing polls. History widgets refresh when a play stops; incident and
  uptime widgets refresh when a server's status changes. Statistics load when
  the page opens or a setting changes. The Notifications widget shows the
  inbox the notification bell already keeps current.

## Default layout

Accounts that have not saved a layout see the built-in layout, or the
administrator's default if one is set. An account with `settings.manage` can
select **Set as default for everyone** in edit mode, and **Remove default** to
go back to the built-in layout. Both are recorded in the audit log
(`dashboard.default_set`, `dashboard.default_removed`). Accounts that saved
their own layout keep it.

## API

| Method and path                    | Permission        | Purpose |
| ---------------------------------- | ----------------- | ------- |
| `GET /api/v1/dashboard`            | signed in         | The caller's layout, with `source`: `account`, `default` or `builtin` (then `layout` is null) |
| `PUT /api/v1/dashboard`            | signed in         | Save the caller's layout |
| `DELETE /api/v1/dashboard`         | signed in         | Reset the caller's layout |
| `GET /api/v1/dashboard/catalog`    | signed in         | Widget types, sizes, settings and limits |
| `PUT /api/v1/dashboard/default`    | `settings.manage` | Set the default layout |
| `DELETE /api/v1/dashboard/default` | `settings.manage` | Remove the default layout |

A layout looks like this:

```json
{
  "version": 1,
  "widgets": [
    { "key": "streams", "type": "active-streams", "size": "s" },
    { "key": "top-shows", "type": "top-media", "size": "m",
      "settings": { "kind": "show", "range": "30d", "limit": 10, "server": 2 } }
  ]
}
```

The server refuses (400 `invalid_layout`) a layout with an unknown widget
type, a size the widget does not support, an unknown setting or a value out
of range, a duplicate or malformed key (1 to 32 lowercase letters, digits or
hyphens), more than 40 widgets, or unknown fields. Bodies over 16 KiB are
refused with 413. A layout is a display preference only: the data endpoints
enforce permissions and server scope as always.

Layouts are stored in the `dashboard_layouts` table (one row per account,
deleted with the account); the default is the `dashboard.default_layout`
setting. A stored layout that no longer validates after an upgrade is ignored
and the default is shown instead.

## Stream slots

Shows how many streams and video transcodes each server runs and, for the
chosen server, what is playing. Enter the limits under **Servers → Edit →
Maximum streams / Maximum video transcodes**; a server without a limit shows
only its count. The widget is not part of the built-in layout: add it with
**Customize → Add widget**.

- Paused streams count, because they still hold a session.
- A stream counts as a video transcode when the server says the video is
  re-encoded. Without that information Waywatch compares the codec and the
  height of the source with what is delivered. Audio-only transcodes do not
  count.
- A server is near its limit with one slot left or from 90% of a large limit.
- The limits are only shown. To be told when a server is too busy, use a
  [rule](rules.md).

## Adding a widget (development)

1. Add the type, sizes and settings to `internal/dashboard/catalog.go` and the
   same entry to `frontend/src/lib/dashboard/catalog.json` (a Go test fails
   when they differ).
2. Describe it in `frontend/src/lib/dashboard/widgets.ts`: title,
   description, required permissions, default size and settings.
3. Write the component in `frontend/src/lib/components/dashboard/widgets/`
   and register it in `components.ts`. Load data with `useShared` from
   `dashboard/shared.svelte.ts` so identical requests are shared, and use
   `WidgetCard` or `TileCard` for the frame.
