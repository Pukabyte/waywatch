# Changelog

All notable changes are documented here. The project follows
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- **API request alerts**: Waywatch can show and change the limits of an external program that counts the API requests of one account. It is listed under Rules when `WAYWATCH_API_MONITOR_DIR` is set, and says so when the program stops reporting. Waywatch does not count the requests itself (`docs/api-request-monitor.md`). Thanks to Pukabyte (#58).

## [0.1.0-beta.46] - 2027-01-01

### Added

- **Analytics** has a calendar under Custom: press the first and the last day. Today, Yesterday, This month, Last month, This year and Last year are one press. Dates can still be typed. **History** has the same calendar under Dates, where the start or the end can stay open.

### Changed

- Choices such as the period on Analytics or cards and list on Live Activity look the same everywhere, and the marker slides to the new choice. The line under section tabs does too. Notices at the bottom of the screen slide in and out. Reduced motion turns all of it off.
- On **Analytics**, the change against the period before sits in its own label beside the number, and the digits that change fade over to the new ones.

### Fixed

- **Libraries**: Watching, Cold content and Formats now show which period is chosen.

## [0.1.0-beta.45] - 2027-01-01

### Changed

- **New logo**: a ribbon in the shape of a W, in the app, on the sign-in page, in reports and as the app icon. An installed app can keep showing the old icon until it is installed again.

### Fixed

- **Artwork of Silo servers** now also shows when Silo links to pictures on TMDB, MediUX or TheTVDB instead of serving them itself. Waywatch downloads those from the three services directly, so they see the address of your Waywatch server and which pictures it asks for, but nothing about viewers (`docs/privacy.md`). Thanks to Pukabyte (#55).

## [0.1.0-beta.44] - 2026-12-31

### Added

- **When people watch** on the Analytics page: a heatmap of plays by weekday and hour. It replaces the two separate charts for time of day and day of week. The numbers for every hour are in its table view.
- The numbers at the top of **Analytics** show how they changed against the period of the same length before.
- **Active streams** on the Overview shows the peak and the course of the last 24 hours. **Unique viewers**, **Playback methods** and **Bandwidth** show who is watching, the split and the transcoded share at every size.
- A green accent color.
- `GET /api/v1/stats/breakdown` accepts the dimension `day_hour`: 168 values, from Monday 00:00.

### Changed

- **Themes** are calmer: surfaces are close to grey and the coloured glow behind the pages is gone, so posters and charts stand out. There are now four dark themes (Midnight, Graphite, Umber, True black) and two light ones (Daylight, Paper). Cinema and Ember become Umber, Forest becomes Graphite, Aurora becomes Midnight, Blossom becomes Paper and Sage becomes Daylight.
- Rankings on the **Analytics** and **Libraries** pages are compact lists with a bar behind each name, three to a row on wide screens, instead of charts with axes. Long names are no longer cut off after 22 characters.
- Colours of playback methods are only used for playback methods. Other charts use the accent color.

### Fixed

- The **Day of week** chart on the Analytics page showed every day one day off: Monday's plays appeared under Sunday.
- Playback method badges are readable in the light themes; their text was too pale.

## [0.1.0-beta.43] - 2026-12-31

### Fixed

- **Backdrops and title logos** now also show for Silo servers, on the Overview and in Live Activity. Before, Waywatch only asked Silo for posters. They need the administrator API key in the server's settings, or a monitoring key that also has the `catalog:read` scope.

## [0.1.0-beta.42] - 2026-12-31

### Fixed

- The **endpoint speed test** no longer reports a speed that is too low. It counted every read as a full 32 KiB against its own speed limit, even when less data arrived, so with a limit of 2 Mbit/s it could measure about 1.5 Mbit/s. Thanks to Pukabyte (#48).

## [0.1.0-beta.41] - 2026-12-31

### Added

- **Automatic imports** can be turned on and followed under **History → Import**: per server, how often, when it ran last and why it failed. Before, this was only possible through the API.
- **Devices** on a server's page: the media server's own device list, with the app, the last user and when it was last used. It also has devices that signed in but never played anything. Emby, Jellyfin and Silo, and Plex when Waywatch reads its database.
- **Custom roles** under **Settings → Accounts**: choose exactly what an account may see and do. An existing account can now get another role or other servers, or be disabled, which signs it out. Before, accounts could not be changed after they were created.
- **Single sign-on** with any OpenID Connect provider, such as Authentik, Authelia, Keycloak or Google. People connect their account under **Settings → My account**, or get an account on first sign-in when you choose a role for that. Passwords keep working. See `docs/single-sign-on.md`.
- **Encrypted backups**: set `WAYWATCH_BACKUP_PASSPHRASE` and every new backup is encrypted. `waywatch restore` opens them with the same passphrase.
- **Backups in S3 storage**: Waywatch can copy every backup to Amazon S3 or compatible storage, and removes old automatic copies. Set it up with the `WAYWATCH_BACKUP_S3_*` variables (`docs/backup-and-migration.md`).
- Releases are **signed**: the container images and the agent programs carry a GitHub attestation that shows they were built from this repository, and a list of every component they contain (SBOM). How to check one: `docs/verify-downloads.md`.

### Fixed

- Reloading the page while it asks for the two-factor code no longer means entering the password again.
- On a phone, a page with a wide table (such as Settings → Accounts) no longer scrolls sideways as a whole; only the table does.
- **History** filtered by server or date, or with active plays included, no longer reads every play to count the results. With 5 million plays, the last 30 days went from 0.9 s to 0.01 s. This was slow since 0.1.0-beta.30.
- Waywatch starts watching a server sooner after a restart when that server has a long history: it no longer reads all of its plays to find the ones that were running.

### Security

- Somebody who may manage accounts can no longer give out more than they have themselves. This also applies to API tokens: a token needs every permission of the role it assigns, so it cannot create administrators.

## [0.1.0-beta.40] - 2026-12-31

### Added

- **List view** for Live Activity: one row per stream with its viewer, server, progress and playback method. Click a row for the source, what is delivered and the transcoder. Switch between **Cards** and **List** at the top of the page; the choice is kept in this browser.
- **Stream slots** widget for the Overview: streams and video transcodes per server against the limits you set, and what is playing on the chosen server. Add it with **Customize**.
- A server can have a maximum number of streams and of video transcodes (`max_streams` and `max_video_transcodes` in the API). They are only shown; Waywatch does not stop or block streams because of them.

### Fixed

- The **Users** page and the rule editor no longer break when two servers have the same display name.

## [0.1.0-beta.39] - 2026-12-30

### Fixed

- Quick search keeps the keyboard focus when it is opened while a page is still changing. Before, what you typed could go nowhere.

## [0.1.0-beta.38] - 2026-12-30

### Changed

- The cards on **Live Activity** show the backdrop and the title logo of what is playing. A title without a logo is written as text, and one without a backdrop uses its poster. Silo offers monitoring keys only posters, so its cards always use those.
- The rows of the **Playing now** widget show the backdrop, the resolution and the time left, with the progress bar in the colour of the media server. They grow to fill the widget when few streams are running.

## [0.1.0-beta.37] - 2026-12-30

### Added

- A Silo server can have a second, **administrator API key**. Silo only pushes live events to a key limited to `admin:monitor:read`, and only shows libraries, scheduled tasks and its activity log to an administrator key without scopes, so one key could not do both. The second key is optional, stored encrypted, never shown again, and used only to read those three lists. Thanks to Pukabyte (#42).

### Fixed

- Live updates start right after a server is added or its key is changed. Before, a server whose live events were detected only then was polled until Waywatch connected to it again. Thanks to Pukabyte (#41).
- Database connections to Silo are closed when a server is changed, removed or an import ends, and idle ones after 30 seconds. They could add up until Silo's PostgreSQL refused new ones. Thanks to Pukabyte (#40).

## [0.1.0-beta.36] - 2026-12-30

### Fixed

- The progress of a library sync could say that more items were read than the server has, such as "1,476,476 of 8,200". The total only counted some of the libraries. It now covers all of them, or is left out when it is not known. The sync itself was not affected.
- Quick search opens again when Ctrl+K is pressed right after it was closed.
- Missing spaces between words, for example in the sync progress, the **Active streams** and **Bandwidth** widgets, uptime details, library tables, people and the status page.

## [0.1.0-beta.35] - 2026-12-30

### Added

- **Scheduled tasks** of each media server: when a task runs, when it ran last, how long it took, its progress and the error when it failed. Plex does not report when its tasks ran last. Open it from the server's card on the **Servers** page.
- **Activity log** of each media server: sign-ins, plays, failures and changes as the server recorded them, linked to its users. Plex has no activity log. It needs the permissions to view servers, view users and run diagnostics, and addresses in the text are hidden from accounts that may not see them.
- Both are read from the server when you open them. Waywatch does not store them and does not start or stop tasks.
- `GET /api/v1/servers/{id}/tasks` and `GET /api/v1/servers/{id}/activity-log`.

### Changed

- Library syncs go easier on large servers. They pause longer between pages when the server answers slowly (twice the time of the last page, at most 30 seconds), and they read 200 items per page instead of 100 on servers without quick syncs, so a library of 200,000 items takes half as many deep page reads. A page that takes over 4 seconds halves the next page (down to 25 items) so long queries do not block playback writes on the server; pages under 1 second grow it back.
- New `WAYWATCH_LIBRARY_SYNC_WINDOW` (for example `02:00-06:00`) limits scheduled complete syncs to quiet hours; a sync that is running when the window closes continues the next night. Quick syncs and removal checks wait until an unfinished complete sync is done, so choose a window long enough for one. New `WAYWATCH_LIBRARY_PAGE_DELAY` sets the least pause between pages.

## [0.1.0-beta.34] - 2026-12-29

### Added

- **Quick search**: press Ctrl+K (Cmd+K on a Mac) or use the search field at the top of every page to find pages, settings, servers, users, movies and shows, or to search the history. It only lists what the account may see.
- `/libraries?tab=items&q=` opens the library items with a search filled in.
- A start with a data folder Waywatch cannot write to now says so, with the command that fixes it, instead of a database error.
- The installation guide shows how to start with a named volume, which needs no folder permissions.

### Changed

- Waywatch opens faster in the browser: a first visit over a 10 Mbit/s connection takes about a third less time, 1.0 seconds instead of 1.5 in a test. It loads far fewer files, and the checks at the start run together.
- Pages fade in when you move between them, and a thin line at the top shows when the next page takes a moment to load. Neither moves with reduced motion turned on.
- The top bar no longer repeats the title of the page.

## [0.1.0-beta.33] - 2026-12-29

### Changed

- API answers are sent compressed when the browser accepts it, about a tenth of the size. This helps most on slow connections. Answers under `/api/v1/auth/` stay uncompressed because they carry a security token.
- The **Libraries** pages load faster on a long history: with a million plays, content nobody watches takes 1 second instead of 4, and most watched, transcoding and library statistics over a year take 2 to 3 seconds instead of 5 to 7.
- The page of a user with very many plays loads about twice as fast, and so does its list of other accounts on the same addresses.
- **Shared addresses** has pages of 25 addresses, and shows 8 accounts per address until you open the rest. A server with thousands of users could make it load 20 MB at once.
- `GET /api/v1/users/shared-addresses` takes `limit` (default 25, at most 100) and `offset`, lists at most 50 accounts per address, and adds `account_count` and `mixed`.
- On phones, small overview figures sit two in a row, notification rules fit the screen with their buttons in view, and the buttons of a server share one row. The history filters fill whole rows on wide screens.

### Fixed

- Person and user pages repeated the number of plays, as in "126 126 plays".
- Counts of one said "1 plays", "1 users" and the like in many places.
- Missing spaces, such as between a client and its version on the Devices page.

## [0.1.0-beta.32] - 2026-12-29

### Added

- **Link to person** finds the person while you type, by the name of the person or of any linked account. The closest match comes first and small typos are forgiven. Before you type, it offers people with a name like the account's.
- The People page has a search and pages, so it stays quick with thousands of people.
- Rules and notification rules have a field to find users and add them to *Only these users* and *Never these users*, instead of typing exact names from memory.
- **Delete history** can be limited to a user picked in the dialog. Before, that needed a user filter on the History page.
- `q`, `limit` and `offset` in `GET /api/v1/people`, and `sort=match` in `GET /api/v1/users`.

### Changed

- Reviewing an import has one search field per user to pick an existing user, instead of a list and a separate search shared by every row.

### Fixed

- The help text of *Only these users* and *Never these users* in rules said IDs work. Rules only match names.

## [0.1.0-beta.31] - 2026-12-29

### Added

- **Users → Shared addresses** lists the IP addresses more than one person played from, the ones a disabled account used first. The page of a user or person shows the other accounts on the same addresses. Both need permission to view addresses. See `docs/users.md`.
- Rules *Playing from a disabled account's address*, to notice someone who was banned returning with a new account, and *Many people on one address*, each with a preset. They only notify and never write the address. See `docs/rules.md`.
- **Rank by** (watch time, plays or viewers) in the settings of the Top movies and Top shows widgets, and `sort` in `GET /api/v1/stats/top`.

### Changed

- Top movies and Top shows on the dashboard and in Analytics are ranked by watch time instead of plays, and every figure says what it is. Repeated starts of one title no longer push it to the top. Reports still rank by plays.

## [0.1.0-beta.30] - 2026-12-29

### Added

- Rule *Unusually many plays*, with presets for more than 200 videos in a day and more than 60 in an hour by one account, to find scripts that index or download the library. Attempts watched for 0 seconds count. See `docs/rules.md`.
- Short attempts can be listed in History (**Show: Short attempts**), and a user's page shows how many there were.

### Changed

- A play now has to be watched for at least 30 seconds to count, also when it was imported or its session stayed open longer. Change the minimum under **Settings → Privacy & data retention → What counts as a play**. This also applies to plays already recorded, so totals can drop after the update. Nothing is deleted: the rest is kept as short attempts. See `docs/metrics.md`.
- Live plays under 30 seconds are kept as short attempts instead of being deleted. They can have their own retention period.

## [0.1.0-beta.29] - 2026-12-28

### Added

- IP address history on user and person pages: each address someone played from, with plays, first and last use, the latest device and, with geolocation on, the place. Accounts without permission to view addresses see nothing, or only networks, as the privacy settings say.

## [0.1.0-beta.28] - 2026-12-28

### Added

- Select a viewer's name to open their profile: in Top users on the dashboard and in Analytics, Now Playing, Recently watched, Live Activity, History and Devices.
- The Silo profile a viewer watches from is shown after their name, as in `bob (Kids)`, in Now Playing, Live Activity, History and the history export. On Plex, Home users already appear as separate users; Emby and Jellyfin have no profiles inside an account.
- Email addresses on user profiles. Type them, or turn on **Settings → People & contacts → Read email addresses from the media servers** (off by default). Silo reports them, Plex addresses are read from plex.tv, Emby has them only for some Emby Connect accounts, and Jellyfin has none. Only accounts that manage users see them.
- Link users to clients in WHMCS. Set your WHMCS admin address, give a user a client ID, and open the client from the user's page or find the user by client ID. Waywatch never contacts WHMCS. See `docs/users.md`.
- Quality badges from a badge pack of your choice, such as 4K, Dolby Vision, Remux and Atmos, on live streams, play details and library items. Paste the address of a pack in the Nuvio format in **Settings → Appearance → Quality badges**. Off until you do. See `docs/appearance.md`.

### Changed

- Top users in Analytics is a list with watch time instead of a chart with a separate table.
- Settings → Linked people is now called People & contacts.

## [0.1.0-beta.27] - 2026-12-23

### Changed

- Waywatch asks media servers for far less while people are watching. Plex and Silo already push what changes, and Waywatch now uses that instead of downloading the whole session list again. In a synthetic test with 200 streams, session list requests fell from 69 to 12 a minute on Plex and from 24 to 2 on Silo, and changes show up sooner. The list is still read once a minute on Plex and every 30 seconds on Silo as a check. See `docs/performance.md`.
- Posters are kept in memory (up to 32 MB), so a media server prepares each one once instead of once per browser.
- Servers that answer slowly are asked less often.
- Emby and Jellyfin are asked to send routine session updates every 5 seconds instead of every 1.5 to 2.

### Fixed

- Progress bars take the age of the last position report into account.

## [0.1.0-beta.26] - 2026-12-23

### Fixed

- Pausing an Emby stream that is being transcoded no longer empties the Delivered column on its card when Emby stops sending those details. The last values Emby reported stay, marked "last reported", for up to 30 minutes or until the stream resumes or changes. Bandwidth figures and alert rules use them too while the stream is paused. If Emby never sent the details, the card says so. Thanks to Pukabyte (#26).

## [0.1.0-beta.25] - 2026-12-23

### Added

- Reports are now sent to Discord and Telegram as a picture that looks like the email, instead of a text summary. Slack gets it too once its channel has a bot token and a channel ID, because Slack webhooks cannot carry files. The report editor has a Chat picture preview and a switch to go back to text, and reports can be downloaded as PNG. Reports with titles the built-in fonts cannot draw, such as Japanese or Arabic, are sent as text. See `docs/reports.md`.
- Items deleted from Plex and Silo servers read through their own database are noticed within about two hours instead of up to two days. Waywatch checks hourly which tracked items still exist, and ignores the result when a large part of the library is missing at once. `WAYWATCH_LIBRARY_REMOVAL_INTERVAL` changes the interval.

### Changed

- The frequent library sync of a Silo server read through its own database finds what changed much faster when little has changed, which is the usual case. On a large library a one-hour window went from about 22 to 5 seconds. Catching up after several days takes longer than before (about 9 seconds instead of 1 for a week). Thanks to Pukabyte (#25).

## [0.1.0-beta.24] - 2026-12-23

### Added

- Automatic history imports now work for Plex and Silo as well as Emby. They are off until you enable them per server through the API, see `docs/imports.md`. Servers that are due take turns, and accounts not seen before are added by their exact id. Thanks to Pukabyte.
- `WAYWATCH_DB_CACHE_MB` (or `--db-cache-mb`) sets how much memory the database cache may use in total, from 16 to 1024 MB. The new default is 64 MB; before, it was about 22 MB. Large libraries read less from disk, and on Windows their genre, actor and recommendation lists load about a third faster. On Linux the difference is small. Waywatch can use up to about 40 MB more memory while busy; to keep the earlier use, set it to 22.

### Changed

- The database of a large library is much smaller. Each genre and actor name is now stored once instead of once per item: with a million items and fifteen names each, a 1.4 GB database becomes 670 MB. Popular genres and actors load faster too. After the upgrade Waywatch converts the existing names in the background, which can take five to ten minutes, or longer on a slow disk, for a library that size, and keeps working normally meanwhile. When the log says it is done, use Compact database under Settings > Privacy & data retention to give the space back to the disk. See `docs/performance.md`.

### Fixed

- Plex history imports no longer add a second play for something Waywatch already recorded live. Plex reports when an item was marked watched, near the end of the play, and only plays that started within five minutes of that were recognised.
- A full Plex history import no longer stops silently after 400 pages. Thanks to Pukabyte.
- Searching the Libraries page is much faster on very large libraries. With a million items, a search for a title took 0.5 s or more, and several seconds for some; most now take 10 to 230 ms. Searches of one or two characters, very common words, series and removed items still read the titles as before. Results are the same.
- Library syncs save new and changed items in about a third of the time.
- Searching the library with an account that has access to no server gives an empty list instead of an error.

### Upgrading

- Back up first: beta.23 cannot open the database once beta.24 has upgraded it.
- The library search index is built in the background after the first start (about half a minute for a million items). Until then searches work at the earlier speed. It adds about 17 MB per million items to the database.

## [0.1.0-beta.23] - 2026-12-22

### Added

- Themes, under Settings > Appearance. Dark: Midnight, Cinema, Ember, Forest, Aurora, Graphite and True black. Light: Daylight, Paper, Blossom and Sage. Each is a whole look with its own surfaces, accent and background glow, and "Match system" keeps one theme for dark and one for light. See `docs/appearance.md`.
- Emby, Jellyfin, Plex, Silo, and every integration, notification channel and import source with a logo of its own now shows it.
- Metrics count and time the requests Waywatch makes to each media server, and its local database reads, by kind of operation: `waywatch_provider_operations_total` and `waywatch_provider_operation_duration_seconds`. Metrics stay off by default. See `docs/prometheus.md`. Thanks to Pukabyte (#21).

### Changed

- Reading a large Plex library from its local database no longer slows down the further it gets: each page continues from the last item read instead of counting past all earlier ones. Selecting one page three quarters of the way through 837,000 episodes went from 422 ms to under 1 ms. A sync already under way carries on. Thanks to Pukabyte (#21).
- A warmer look. The default is now Midnight, a deep ink blue; for the earlier grey choose Graphite. An accent colour other than cyan that you already picked is kept.
- The Overview greets you and says how many streams are running, its tiles have icons, and each stream under Playing now is washed in its poster's colours.
- New interface icons: Solar Bold Duotone by 480 Design, replacing Phosphor.
- The collapsed sidebar is tidier. The wide scrollbar that pushed the icons off centre is gone, thin lines separate the groups, and every icon shows its name on hover or keyboard focus. More icons fit on screen, and the menu fades at the edge when there is more to scroll to.
- The open sidebar has a slim scrollbar that matches the theme.

### Fixed

- The unfilled part of a stream's progress bar is visible in light themes.

## [0.1.0-beta.22] - 2026-12-22

### Fixed

- The Requests page no longer loads every movie and series in the library on each visit. With a million items that took 24 seconds; it now takes about a quarter of a second, plus the time the request manager needs.
- The Devices page no longer reads the whole play history once for every device. With 100,000 plays and a few thousand devices it did not finish in 6 seconds; it now takes 0.03 s. Forgetting a user uses the same index.
- Clearing out library items that were removed long ago no longer holds up other changes. Deleting 500 of them took over 25 seconds with 250,000 recorded library changes; it now takes 0.1 s.

### Changed

- The Requests page asks the request manager only for titles that are not in the library, so it makes far fewer calls after a restart. Requests found by id show the library's title.

### Upgrading

- The first start builds three small indexes. That took about a second with a million tracked items and 100,000 plays.

## [0.1.0-beta.21] - 2026-12-22

### Fixed

- A person's page, and the most played genres and actors on the Libraries page, no longer hang with a large library. With a million items they did not finish in 15 seconds or more; they now take about half a second or less.
- An episode with genres of its own counts only those on a person's page, not its series' as well. This matches the Libraries page.

## [0.1.0-beta.20] - 2026-12-22

### Added

- Emby 4.11 movie and TV libraries can be read from Emby's own database when a server has a local database file set, instead of thousands of API requests. The file is only ever read. Thanks to Pukabyte.
- If that database stops being readable during a sync, Waywatch keeps its place and tries again for an hour before listing the library through the API. See [local-database.md](docs/local-database.md#emby-catalog-continuation).

### Upgrading

- Emby 4.11 servers that already have a local database file set start using it for libraries on the next sync. This has been compared with a real server on a small sample only, so check the item count and storage on the Libraries page afterwards. To go back to the API, clear the file path on the server.

## [0.1.0-beta.19] - 2026-12-22

### Changed

- Servers take turns during library syncs. A server yields after 10 pages and later resumes where it stopped, so one very large library no longer holds up the others for hours. Thanks to Pukabyte.
- A library can now have up to 80,000 pages, up from 20,000, and a sync that reaches the limit can be retried without a restart. Thanks to Pukabyte.

### Fixed

- Slow Emby library pages no longer end a sync as easily. A page may take up to 40 seconds, and one that times out is tried once more with fewer items. Live activity keeps its shorter limits. Thanks to Pukabyte.

## [0.1.0-beta.18] - 2026-12-22

### Added

- Sorting on the lists across the app. Select a column header to sort by it, and again to reverse it; the main lists have a sort menu on phones. History sorts by start and watched time, and logs stay newest first. Users and people sort by name, plays, watch time and last activity, and library items by title, size, run time and date added, across all pages and not only the one shown. The API takes the same choices as `sort`.

### Changed

- Large libraries load much faster. With a million items the Libraries status and overview answer in about 2 ms (they took 3.5 s and 21 s), sorted item pages in 2 to 3 ms, never watched items in 0.2 s (44 s before) and cold content in 0.8 s (10 s before). See [performance.md](docs/performance.md#large-libraries).
- Returning to a list shows its last content at once while it refreshes. This is kept in memory only and forgotten at sign-out.
- The app's own scripts and styles are sent compressed.
- Live Activity gives the full width to the streams. Recent events moved below them, the summary is one line, and the stream cards are quieter and line up.
- The Users page is a table on wide screens, and section labels are no longer in capitals.

### Upgrading

- The first start builds new indexes for the library. That took 30 seconds with a million tracked items and added about 150 MiB to the database; most installations will not notice it. Let it finish before restarting the container.

## [0.1.0-beta.17] - 2026-12-22

### Fixed

- A library sync that failed once and then resumed no longer keeps showing the old error. The error clears when a page is successfully saved, and a later failure still records its own. Thanks to Pukabyte.
- A saved Silo library cursor no longer fails with `invalid_cursor` after the page size changes. Continuation cursors now remember the page size they were issued with, and older cursors retry once at the historic 100-item size. Thanks to Pukabyte.

## [0.1.0-beta.16] - 2026-12-22

### Fixed

- "Stall suspected" no longer fires during normal Plex playback. Plex clients report progress in roughly ten-second steps, so a stall now needs at least 20 seconds without progress as well as two unchanged observations. One event is recorded per frozen period, and the live badge uses the same condition. Thanks to Pukabyte.
- Plex direct-play sessions now fill in the delivered stream, so the Source to Delivered table no longer shows "Not reported" for every field. Missing details stay empty. Thanks to Pukabyte.

## [0.1.0-beta.15] - 2026-12-22

### Changed

- New duotone icon set (Phosphor, MIT) across the app, including play, pause and stop.
- Provider badges now show a branded tile with the provider's initial in place of a coloured dot.
- Refreshed look: Hanken Grotesk typeface, softer cards, poster-led Playing now, Recently watched and History rows, quieter tinted badges, and a lighter card shadow in the light theme.
- Client addresses on live sessions show an IPv4/IPv6 tag. IPv4-mapped addresses (`::ffff:1.2.3.4`) are shown as plain IPv4 and long IPv6 addresses are shortened, with the full address on hover.
- The status page banner uses a tinted border in place of a thick side bar.

### Fixed

- The Users list showed the linked-account count twice ("2 2 accounts").
- Missing spaces in the library sync summary line.
- The Playback methods tile no longer cuts off "Direct stream".

## [0.1.0-beta.14] - 2026-12-22

### Added

- Automatic Emby history imports: opt-in, per-server schedules that import settled Playback Reporting plays from the last seven days. Plays still in progress are deferred and duplicates are skipped. Configured through the API (`/api/v1/imports/schedules`). Thanks to Pukabyte.
- The local database connection test now reports readiness per feature (local, API only, or fallback) for Plex, Emby and Silo, and rejects a database engine that doesn't suit the provider. Thanks to Pukabyte.

### Fixed

- Server-pull imports now release their local database handle and no longer leave an unused import behind when another import is running.

## [0.1.0-beta.13] - 2026-12-22

### Added

- Optional per-server local database, owner-controlled and off by default.
  Point a server at the media server's own SQLite file (mounted read-only) and
  supporting adapters read library, user and history data from it instead of
  paging the API, falling back to the API automatically if the file is missing,
  locked or not the expected schema. Plex and Jellyfin read library items and
  counts, Plex also users and devices, Emby and Jellyfin read Playback
  Reporting history. Silo, which uses PostgreSQL, takes a connection URL for a
  read-only role instead: it is stored encrypted, never returned or logged,
  and every session is read-only. Live sessions always stay on the API. See
  docs/local-database.md.

### Changed

- Library tracking no longer pages the whole catalog every 6 hours on servers
  that can list only what changed. Quick syncs fetch the items changed since
  the last sync every 15 minutes (`WAYWATCH_LIBRARY_INCREMENTAL_INTERVAL`,
  negative turns them off) and shortly after the server announces a library
  change. The complete sync that detects removals now runs every 24 hours on
  those servers (still 6 hours elsewhere; `WAYWATCH_LIBRARY_SYNC_INTERVAL`
  overrides both), and their pages hold up to 200 items.

### Fixed

- Plex real-time events connected to the wrong WebSocket path and always got a
  404, so Plex was polled instead. The path is now `/:/websockets/notifications`.

## [0.1.0-beta.12] - 2026-12-21

### Changed

- Refreshed the app shell: the sidebar groups pages into sections, page and card
  headers are clearer, and the Activity, Agents and Probes pages open with a
  summary strip (contributed by Pukabyte).
- Emby and Jellyfin sessions the server pushes over its WebSocket are used
  directly instead of being fetched again, which removes most session polling
  on those servers.
- A burst of server events now causes a single session fetch (at least 750 ms
  apart) instead of one per event.
- Emby library scans ask for the total item count only on the first page.

## [0.1.0-beta.11] - 2026-12-21

### Added

- Transcode notifications can be limited to video that is downscaled. Set
  "Source video at least" to 2000 and "Delivered video at most" to 1080 on an
  Excessive transcoding or Playback started rule to be told only about 4K video
  transcoded down to 1080p or lower. Audio-only transcodes and same-size
  re-encodes are ignored.

## [0.1.0-beta.10] - 2026-12-21

### Fixed

- When stopping a stream or sending a message fails, the page now shows why.
  A Silo key without the `admin:sessions:control` scope, a refused or revoked
  key on any server, and a session that has already ended each get a plain
  explanation instead of a bare "HTTP 403".

## [0.1.0-beta.9] - 2026-12-20

### Added

- Accounts with the same name on different servers are linked into one person
  automatically (setting on by default, manual unlinks are remembered), and the
  Users page shows one row and one page per person: combined time watched,
  devices, clients, favourite genres and per-server breakdown.
- Transcode insights (Diagnostics): why streams transcode, ranked causes by
  client and reason, plain-language recommendations and a what-if figure.
- Optional offline IP geolocation from a local `.mmdb` file (off by default,
  no network lookups): countries and cities on Analytics.
- Library: a Cold content tab (items not watched in N days, reclaimable
  storage, CSV export), per-library statistics and completion rates.
- Account-sharing rule conditions (distinct addresses, distinct devices, a
  sharing score with its inputs shown) and a library of notify-only rule
  templates.
- Requests page: Seerr, Jellyseerr and Overseerr requests matched to whether
  they were watched.
- Home Assistant summary endpoint with copy-paste sensor configuration, and
  curl examples in the API docs.
- Pushover and Matrix notification channels; poster thumbnails and a one-click
  preset for the weekly "recently added" newsletter; an install button and
  shortcuts for the mobile app.
- A static demo with sample data, built for GitHub Pages (`pnpm build:demo`,
  workflow `pages.yml`).
- Rule conditions for stream resolution (for example 4K) and new devices, with
  matching notify-only templates.
- Places seen per person and per account when geolocation is on; the setup
  checklist now ticks off import and notification steps it can detect.
- A first-run setup checklist on the Overview, and a backup, restore and
  migration guide.

### Changed

- Transcoding notifications now say why. Server reason codes become plain
  words ("audio codec not supported by the client"), and each session shows
  what happens to the video and audio ("Audio: transcoding TrueHD 7.1 to AAC
  stereo", "Video: untouched"), plus burned-in subtitles, the hardware encoder
  and transcoder speed when the server reports them. Play events carry the same
  detail.
- Default Discord embeds lay out the details as fields for every alert type
  (per-session transcodes, user, device and method on plays, last error on
  offline servers, certificate host and expiry, and so on).

## [0.1.0-beta.8] - 2026-12-20

### Changed

- Discord notifications are sent as "Waywatch" with the Waywatch icon as the avatar by default, and the default embed has an author line, a severity emoji, and Platform and Alert fields. ntfy notifications carry the Waywatch icon.

## [0.1.0-beta.7] - 2026-12-20

### Fixed

- Live Plex sessions failed to decode because their scalar `guid` was read into the tag list `Guid`; it now has its own field.
- A data race between adding a server and reading its provider (`Tracker.Provider`) that made the race-detector test fail intermittently in CI.

## [0.1.0-beta.6] - 2026-12-20

### Added

- Clicking a stream in the overview's "Playing now" widget opens Live Activity scrolled to that stream with its details shown.

### Fixed

- Silo client names joined with plus signs, such as `Jellyfin+for+Android+TV`, are decoded.

## [0.1.0-beta.5] - 2026-12-20

### Added

- Analytics has a Servers chart ranking media servers by plays.

### Fixed

- Live Activity and the overview no longer jump around: the recent events list has a fixed height, and a stall warning replaces the status label instead of adding a row. Cards no longer shrink once they have grown.
- Silo streams show poster art (read from the signed poster URLs in Silo's catalog; not yet verified against a live server).
- Client and device names that arrive percent-encoded from Silo, such as `Plezy%20Linux`, are decoded.

## [0.1.0-beta.4] - 2026-12-18

Fixes found by checking Waywatch against live Jellyfin, Emby, Plex and Tautulli servers, real host sensors and public CDNs, and faster statistics at large history sizes. The limitations listed for 0.1.0-beta.1 still apply, except where noted under Verified.

### Changed

- Year-long peak concurrency and the diagnostics overview read plays in parallel: at 1M synthetic plays they went from 279 to 138 ms and from 343 to 147 ms, with the same results.
- Diagnostics overview findings of equal severity, and plays that start at the same instant, are listed in a fixed order.
- `network_throughput` notification rules need `min_mbps` of at least 0.1, like the matching rule condition.
- Documented running the macOS agent as a launchd daemon (property list, file permissions, logs, restart, stop and removal).

### Fixed

- On Windows, an NVIDIA GPU was reported twice (by nvidia-smi and by the GPU Engine counters), so GPU alerts fired twice.
- Fastly `X-Cache` lists such as `MISS, HIT, HIT` are read as cache hits, and newer Fastly node names show the edge location.
- The Jellyfin library listing reported MP4 files with ffprobe's container list instead of `mp4`.
- Library sync item totals were inflated on Jellyfin, which repeats or changes the total on later pages.
- A movie title that already ends with its year no longer gets the year twice in new-media messages and reports.

### Verified

- Library tracking, new-media notifications and account enable/disable against live Jellyfin 12.4.0, Jellyfin 10.11.11 and Emby 4.10.3.0.
- Plex detection and token errors against an unclaimed Plex Media Server 1.43.6, and the Tautulli 2.19.2 history API; Plex sessions, history and libraries still need a claimed server. Silo still has no runnable release.
- Infrastructure alerts from real readings on a Windows 11 host, and CDN cache detection against live Cloudflare, Fastly and CloudFront.
- The macOS agent as a launchd daemon, in a new `macos-launchd` CI workflow.
- New manual `bench` workflow runs the 1M play benchmarks on Linux and writes the results to the job summary.

## [0.1.0-beta.3] - 2026-12-18

Waywatch is now distributed only as a container image. The limitations listed
for 0.1.0-beta.1 still apply.

### Changed
- Waywatch is distributed only as a container image; releases no longer include server binaries. The monitoring agent is distributed as a container image for Linux hosts and as a native program for Windows and macOS hosts. The install guide no longer covers running the server as a Linux, Windows or macOS program.

### Fixed
- The Docker command shown when adding an agent pins the agent image to the running Waywatch version instead of `latest`, which does not exist for beta versions.

## [0.1.0-beta.2] - 2026-12-18

Fixes a crash of the Overview page in 0.1.0-beta.1. The limitations listed
for 0.1.0-beta.1 still apply.

### Fixed
- The Overview and Analytics pages no longer fail with an error when the top shows list contains two or more shows from the same server.

## [0.1.0-beta.1] - 2026-12-18

First public beta. Not yet verified against live servers or real services:
Plex and Silo (checked only against fixtures built from their published APIs),
library tracking and account enable/disable, CDN comparison against real CDNs,
the temperature, swap, network and container alerts on real sensors, and
performance on Linux. The Jellyfin and Emby adapters were checked against
Jellyfin 12.4.0 and Emby 4.10.3.0. Please report problems with the issue
templates.

### Added
- Backend foundation: configuration, SQLite with WAL and versioned migrations, AES-GCM credential encryption, Argon2id passwords.
- Local accounts with roles (admin, operator, viewer), server scoping, scoped API tokens, CSRF protection, login rate limiting, lockout and audit log.
- Provider contract with dynamic capability detection and automatic platform detection.
- Playback state machine with pause, seek, restart, outage and stale-session handling.
- REST API with generated OpenAPI document, Server-Sent Events, history search and CSV/JSON export, statistics, users, libraries and devices endpoints.
- Media server adapters for Jellyfin (10.11+), Emby (4.8.0.80+) and Silo (native `/api/v2`), with realtime WebSocket events where the server supports them. Capabilities that Waywatch does not use yet are shown as unavailable.
- Position accounting uses only fresh position reports; positions are never extrapolated.
- Two-factor sign-in with TOTP and one-time recovery codes.
- Backups: daily automatic and manual online backups with an integrity check, retention of 7 automatic backups, and offline `waywatch restore`.
- Web interface embedded in the binary: setup wizard, overview, live activity, history with export, analytics, users, libraries, devices, servers and settings, with dark and light themes. Installable as a PWA; API responses are never cached offline.
- Notifications page (rules, channels with test sends, template preview, delivery log, inbox) and a live notification bell in the header.
- Release workflow: tagged versions publish binaries with checksums to GitHub Releases and a multi-arch image to `ghcr.io/taakoofficial/waywatch`.
- Docker image (distroless, non-root), Compose file, Makefile and CI workflow for GitHub and Forgejo Actions.
- Notifications:
  - Triggers: playback started, stopped and completed; server offline (with one-time escalation) and restored; excessive transcoding; estimated bandwidth threshold; new user; new device; TLS certificate expiration of https server URLs.
  - Channels: Discord (embeds and/or text), Slack, Microsoft Teams Workflows (Adaptive Cards), Telegram, email over SMTP (STARTTLS or implicit TLS), Gotify, ntfy, generic signed webhooks, and in-app notifications pushed over SSE.
  - Rules: per-server routing, conditional filters, cooldowns, deduplication and per-channel quiet hours in an IANA time zone.
  - Templates: sandboxed Go templates with preview against sample data, plus test messages.
  - Delivery: bounded queue and worker pool, retries with capped exponential backoff that honour Retry-After, and a pruned delivery log.
  - Channel secrets are encrypted at rest and never returned.
- `user.new`, `device.new`, `server.tls` and `notification` event topics. New users and devices are only announced after a server's first inventory sync.
- Privacy and data retention: per-table retention with previews and confirmation, a daily batched pruning job, database size and compaction, IP storage (full, network only or none), IP masking for accounts without `users.view_ip`, selective history deletion and "forget user". An optional privacy step in the setup wizard.
- Scheduled reports: daily, weekly or monthly summaries (activity, top titles, users and clients, playback quality, estimated bandwidth, server availability, recently added) in any time zone, delivered through notification channels, with preview, "Send now", run history and HTML/CSV/JSON downloads. Email channels can send HTML with inline images.
- History import wizard: Playback Reporting (Jellyfin and Emby, from the server or a TSV backup), Silo playback history, Jellystat v1 backups, Waywatch exports and mapped CSV; preview, server and user mapping that never links accounts by name on its own, duplicate detection, cancel, all-or-nothing commits and rollback. Imported plays keep their provenance.
- Streaming diagnostics: findings with evidence and confirmed/likely/suspected grades, a per-play timeline, transcoder speed sampling, and bounded endpoint tests (DNS, TCP, TLS, first byte, CDN headers, range, throughput) run from the Waywatch host.
- Incidents and uptime: automatic outage incidents with flap suppression, regional incidents from remote probes, manual incidents with public and internal updates, maintenance windows that suppress incidents and offline notifications, and 24h/7d/30d/90d uptime.
- Optional public status page at `/status` that shows only chosen display names and public incidents.
- `waywatch-agent`: a separate monitoring agent with single-use enrollment tokens and revocable per-agent credentials. Reports CPU, memory, disk, network, GPU (NVIDIA, AMD, Intel and Windows GPU engines where available), transcode and container metrics, and runs remote probes (HTTP, DNS, TCP, latency, TLS, HTTP range, capped throughput) with per-location status. Agent binaries and the `ghcr.io/taakoofficial/waywatch-agent` image are part of releases.
- Automated rules: concurrent streams, transcodes, bandwidth, repeated transcoding and server offline conditions with filters, exceptions, hold-for and cooldowns. Actions notify (new `rule_matched` trigger), message viewers or stop streams. New rules start in dry run; messaging and stopping are off by default behind global switches and a per-rule opt-in. Test and replay show matches without acting.
- Prometheus `/metrics` endpoint, off by default, with low-cardinality metrics and an example Grafana dashboard.
- Integrations with Sonarr, Radarr, Lidarr, Prowlarr, Seerr/Jellyseerr/Overseerr, SABnzbd, NZBGet, qBittorrent, Transmission, Uptime Kuma and Cloudflare Tunnel; polled only while enabled, secrets encrypted.
- New permissions: `reports.view`, `reports.manage`, `history.import`, `incidents.view`, `incidents.manage`, `rules.view`, `rules.manage`, `metrics.view`, `integrations.view`, `integrations.manage`.
- End-to-end browser test suite (Playwright) against the production build, run in CI, with a fake Jellyfin server used only as a test fixture.
- Browser push notifications: a Web Push channel with generated VAPID keys, per-device subscriptions that each account manages itself, and delivery limited to accounts that could see the notification in the inbox.
- Infrastructure alerts: notification triggers for host CPU, memory and GPU utilization, low disk space, agent offline and back online, and probe failure and recovery, with hold-for times; matching rule conditions (notify only). An agent can be linked to a media server so its alerts follow that server's routing, maintenance windows and account scope.
- Customizable overview: each account can add, remove, reorder, resize and configure widgets, from the keyboard or by touch; administrators can set a default layout.
- `waywatch recover-account <username> [--remove-2fa]`: an offline command that sets a new random password, clears a lockout and ends the account's sessions, for accounts that can no longer sign in.
- Operator documentation: installation, reverse proxy, configuration reference, upgrading and restore, troubleshooting and a REST API guide, with an index at `docs/README.md`.
- `make bench` and `make loadtest`, with a synthetic data generator (`scripts/benchgen`) and a load test tool (`scripts/loadtest`); measured results in `docs/performance.md`.
- Fuzz targets for the Prometheus text parser, probe check validation, the notification template sandbox, server URL validation and the outbound destination policy.

- Plex Media Server support: sessions with stream decisions, stop playback (Plex Pass), libraries and counts, recently added, artwork, realtime notifications and the server's view history. Sign-in with the owner's `X-Plex-Token`. Migration 0019 allows the `plex` platform.
- Tautulli `get_history` imports into Plex servers.
- People: link media accounts on different servers to one person, with combined totals, a history filter and same-name suggestions that need confirmation. Labels and groups for media users, with users-list and history filters.
- Enable or disable accounts on Jellyfin and Emby from the user page (`users.manage`, confirmation, audit log).
- Library tracking: a bounded, resumable per-item sync (`WAYWATCH_LIBRARY_SYNC_INTERVAL`) records format, size, genres and cast, and additions and removals. The Libraries page gains Overview, Watching, Formats, Items, Changes and Duplicates tabs.
- "New media added" notifications, one digest per sync, never for the first sync. The recently added section of scheduled reports uses tracked items when available.
- Endpoint groups: compare a server's CDN, origin and proxy addresses one after another, manually or on an opt-in schedule, with cache verdicts from documented CDN headers, history and trend charts, and optional remote probe rows.
- `cdn_degraded` and `cdn_recovered` notification triggers and a `cdn_degraded` rule condition.
- Temperature, swap, network throughput, network error, container CPU and container memory alerts as notification triggers and rule conditions, and an optional re-arm margin (`hysteresis`) on host resource triggers.
- Cooldowns, deduplication, hold timers, pending escalations and alert episodes survive restarts; agent and probe changes that happen while Waywatch is stopped are notified after it starts.
- API reference page with search, permission filtering and "Try it" (GET by default; other methods behind a switch and a confirmation). The OpenAPI document now describes parameters, request and response schemas and access, generated from the handlers.
- `scripts/livecheck`, a harness that checks an adapter against a real server; first run against Jellyfin 12.4.0 and Emby 4.10.3.0 (see `docs/research/live-verification.md`).
- CI runs vet and tests on Windows and macOS; a release dry-run workflow builds every binary, checksum and image without publishing; an agent container smoke test runs the server and agent images end to end on Linux.

### Security
An internal audit is written up in [docs/security-audit.md](docs/security-audit.md). Fixed:
- The server connection test could send a stored API key of a server outside the caller's scope to a URL chosen by the caller.
- Server-scoped accounts could use routes that act on every server (accounts, audit log, backups, retention, privacy and status page settings). Routes that need `accounts.manage`, `audit.view` or `settings.manage` now refuse scoped accounts.
- `/metrics` returned metrics for every server to scoped accounts.
- The live event stream forwarded incident, agent, probe and integration events to any account with `activity.view`. Only an explicit list of activity topics is forwarded now.
- Scoped accounts could see and manage other accounts' history imports, and see probe checks tied to servers outside their scope.
- The outbound request guard did not check IPv4 addresses embedded in IPv6 (NAT64, 6to4, IPv4-compatible), `0.0.0.0/8` or the broadcast address.
- Concurrent wrong passwords could exceed the lockout threshold.
- The history CSV export did not guard every text column against spreadsheet formulas.
- Rate limits were keyed by full IPv6 address; IPv6 clients are now grouped by /64.
- Agent enrollment is now written to the audit log.

### Fixed
- The storage view lists only ordinary tables.
- History import from Playback Reporting no longer fails when the plugin's database is briefly locked (found against a live Jellyfin server).
- Jellyfin sessions show one container name instead of the demuxer list.
- Emby transcodes no longer report the source's audio channel count as the output's.
- Emby transcode speed is shown while the WebSocket connection is active.
- The server API key could appear in JSON structured logs.
- A server that was offline across a restart produced a second offline notification.
- An import cancelled just as its analysis started was marked failed instead of cancelled.
- The audit log showed sign-in IP addresses to accounts without the `users.view_ip` permission.
- Low-contrast helper text in selected option cards, and inline links that relied on colour alone.

### Changed
- Pre-aggregated play rollups (hour, day, month; migration 0020), kept exact by triggers and a background refresh, make year-long and all-time statistics and monthly reports several times faster.
- A trigram index speeds up history text search with unchanged results; history filters by method, type and outcome, peak concurrency and the diagnostics overview are faster.
- Cost of the above: the database is about 30% larger at 1M plays, imports take about 77 µs more per row, and migration 0020 takes about 30 s on a 1M-play database.
- Faster peak concurrency, history, statistics, user list, reports and `/metrics` on large histories (new indexes in migration 0014; on a 1M-play test database the database file grows by about 14%).
- Polls write session updates about three times faster.
- Lower idle memory: no password hash runs at startup, and the memory used by a password hash is released after each sign-in.
- Server reachability checks older than 90 days are now pruned automatically.
- Report run history, transcoder samples, endpoint test results, resolved incidents, maintenance windows, daily uptime history, host metrics, remote probe results, the rule activity log and unfinished imports are listed with the other data retention policies.
- In-app notifications that are not tied to a server (other than test messages) are shown only to accounts without a server restriction.
