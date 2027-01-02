package api

import (
	"net/http"

	"github.com/TaakoOfficial/waywatch/internal/auth"
)

// route describes one endpoint. The same table registers handlers and
// generates the OpenAPI document, so documentation cannot drift from code.
type route struct {
	method, path string
	tag, summary string
	public       bool
	perms        []auth.Permission
	h            handlerFunc
}

func P(p ...auth.Permission) []auth.Permission { return p }

func (s *Server) table() []route {
	rt := []route{
		{"GET", "/api/v1/api-monitors/account", "Rules", "Account API request monitor settings and status", false, P(auth.PermRulesView), s.getAPIMonitor},
		{"PATCH", "/api/v1/api-monitors/account", "Rules", "Change account API request alert settings", false, P(auth.PermRulesManage), s.updateAPIMonitor},
		{"GET", "/api/v1/health", "System", "Health status and version", true, nil, s.health},
		{"GET", "/api/v1/setup/status", "Setup", "Whether first-run setup is required", true, nil, s.setupStatus},
		{"POST", "/api/v1/setup/admin", "Setup", "Create the first administrator (only before any account exists)", true, nil, s.setupAdmin},

		{"POST", "/api/v1/auth/login", "Auth", "Sign in with username and password; sets the session cookie", true, nil, s.login},
		{"POST", "/api/v1/auth/logout", "Auth", "Sign out (requires X-CSRF-Token)", true, nil, s.logout},
		{"GET", "/api/v1/auth/me", "Auth", "Current account, permissions and CSRF token", false, nil, s.me},
		{"POST", "/api/v1/auth/password", "Auth", "Change own password; revokes other sessions", false, nil, s.changePassword},
		{"GET", "/api/v1/auth/tokens", "Auth", "List own API tokens", false, nil, s.listTokens},
		{"POST", "/api/v1/auth/tokens", "Auth", "Create a scoped API token (shown once)", false, nil, s.createToken},
		{"DELETE", "/api/v1/auth/tokens/{id}", "Auth", "Revoke an API token", false, nil, s.revokeToken},
		{"POST", "/api/v1/auth/totp/setup", "Auth", "Start two-factor enrollment; returns secret and otpauth URL", false, nil, s.totpBegin},
		{"POST", "/api/v1/auth/totp/confirm", "Auth", "Confirm enrollment with a code; returns recovery codes once", false, nil, s.totpConfirm},
		{"POST", "/api/v1/auth/totp/disable", "Auth", "Disable two-factor (password + code or recovery code)", false, nil, s.totpDisable},
		{"POST", "/api/v1/auth/totp/verify", "Auth", "Complete sign-in with a code when login returned mfa_pending", true, nil, s.totpVerify},
		{"GET", "/api/v1/auth/totp/pending", "Auth", "CSRF token of a sign-in that waits for its code", true, nil, s.totpPending},
		{"GET", "/api/v1/auth/oidc/start", "Auth", "Open the single sign-on provider (?next=); for browsers", true, nil, s.oidcStart},
		{"GET", "/api/v1/auth/oidc/callback", "Auth", "Where the single sign-on provider sends the browser back to", true, nil, s.oidcCallback},
		{"GET", "/api/v1/auth/oidc", "Auth", "Name of the single sign-on provider (empty when off) and whether the own account is connected", false, nil, s.oidcStatus},
		{"POST", "/api/v1/auth/oidc/link", "Auth", "Start connecting the own account to single sign-on; returns the address to open", false, nil, s.oidcLink},
		{"GET", "/api/v1/auth/permissions", "Auth", "List grantable permissions", false, nil, s.listPermissions},

		{"GET", "/api/v1/accounts", "Accounts", "List Waywatch accounts", false, P(auth.PermAccountsManage), s.listAccounts},
		{"POST", "/api/v1/accounts", "Accounts", "Create a Waywatch account", false, P(auth.PermAccountsManage), s.createAccount},
		{"PATCH", "/api/v1/accounts/{id}", "Accounts", "Change another account's role (role_id), servers (server_scope, null for all) or status (disabled; also signs it out)", false, P(auth.PermAccountsManage), s.updateAccount},
		{"GET", "/api/v1/roles", "Accounts", "List roles", false, P(auth.PermAccountsManage), s.listRoles},
		{"POST", "/api/v1/roles", "Accounts", "Create a custom role with permissions you have yourself", false, P(auth.PermAccountsManage), s.createRole},
		{"PUT", "/api/v1/roles/{id}", "Accounts", "Replace a custom role; its accounts change at once", false, P(auth.PermAccountsManage), s.updateRole},
		{"DELETE", "/api/v1/roles/{id}", "Accounts", "Delete a custom role no account has", false, P(auth.PermAccountsManage), s.deleteRole},
		{"GET", "/api/v1/audit", "Accounts", "Administrative audit log (newest first; ?before=id&limit=)", false, P(auth.PermAuditView), s.listAudit},

		{"GET", "/api/v1/providers", "Servers", "Supported media server platforms", false, nil, s.listProviders},
		{"POST", "/api/v1/servers/test", "Servers", "Test a connection and detect platform and capabilities", false, P(auth.PermServersManage), s.testServer},
		{"GET", "/api/v1/servers", "Servers", "List configured servers", false, P(auth.PermServersView), s.listServers},
		{"POST", "/api/v1/servers", "Servers", "Add a server (runs the connection test first)", false, P(auth.PermServersManage), s.createServer},
		{"GET", "/api/v1/servers/{id}", "Servers", "Get a server", false, P(auth.PermServersView), s.getServer},
		{"PATCH", "/api/v1/servers/{id}", "Servers", "Update a server; an empty api_key keeps the stored key", false, P(auth.PermServersManage), s.updateServer},
		{"DELETE", "/api/v1/servers/{id}", "Servers", "Delete a server and its history (?confirm=<server name>)", false, P(auth.PermServersManage), s.deleteServer},
		{"POST", "/api/v1/servers/{id}/refresh", "Servers", "Reconnect and re-detect capabilities", false, P(auth.PermServersManage), s.refreshServer},
		{"POST", "/api/v1/servers/{id}/local-db/test", "Servers", "Test opening the server's local database (SQLite file or PostgreSQL URL) read-only", false, P(auth.PermServersManage), s.testLocalDB},
		{"GET", "/api/v1/servers/{id}/checks", "Servers", "Reachability summary from Waywatch's polls (?hours=)", false, P(auth.PermServersView), s.serverChecks},
		{"GET", "/api/v1/servers/{id}/tasks", "Servers", "The media server's scheduled tasks, read from the server for this request", false, P(auth.PermServersView), s.serverTasks},
		{"GET", "/api/v1/servers/{id}/devices", "Servers", "The media server's own device list, last used first, read from the server for this request (at most 5,000; total counts all)", false, P(auth.PermServersView, auth.PermUsersView), s.serverDevices},
		{"GET", "/api/v1/servers/{id}/activity-log", "Servers", "The media server's own activity log, newest first, read from the server for this request (?limit=&cursor=)", false, P(auth.PermServersView, auth.PermUsersView, auth.PermDiagnosticsRun), s.serverActivityLog},

		{"GET", "/api/v1/sessions", "Live", "Current sessions on every server", false, P(auth.PermActivityView), s.listSessions},
		{"POST", "/api/v1/sessions/{server}/{session}/stop", "Live", "Stop a stream (body: confirm=true, optional message)", false, P(auth.PermStreamsTerminate), s.stopSession},
		{"POST", "/api/v1/sessions/{server}/{session}/message", "Live", "Send a message to a viewer", false, P(auth.PermStreamsMessage), s.messageSession},
		{"GET", "/api/v1/stream", "Live", "Server-Sent Events. Needs activity.view or notifications.view: activity.view receives sessions, play.*, server.*, user.new and device.new; notifications.view receives the notification topic", false, nil, s.stream},
		{"GET", "/api/v1/images/{server}/{item}", "Live", "Artwork proxy (?kind=primary|backdrop|thumb|logo&w=)", false, P(auth.PermActivityView), s.image},

		{"GET", "/api/v1/history", "History", "Search playback history (server_id, user_id, person_id, label_id, provider, method, type, outcome, from, to, q, sort, limit, offset; short=1 lists the attempts too short to count instead)", false, P(auth.PermHistoryView), s.listHistory},
		{"GET", "/api/v1/history/settings", "History", "The watched time in seconds a play needs to count (min_watch_seconds; 0 counts every play)", false, P(auth.PermSettingsManage), s.getHistorySettings},
		{"PUT", "/api/v1/history/settings", "History", "Set min_watch_seconds (0 to 3600). Stored plays are sorted again in the background; none are deleted (unscoped accounts only)", false, P(auth.PermSettingsManage), s.updateHistorySettings},
		{"GET", "/api/v1/history/export", "History", "Export history (?format=csv|json plus the list filters)", false, P(auth.PermHistoryView), s.exportHistory},
		{"GET", "/api/v1/history/{id}", "History", "One play with its event timeline", false, P(auth.PermHistoryView), s.getHistory},
		{"DELETE", "/api/v1/history/{id}", "History", "Delete one finished play", false, P(auth.PermHistoryDelete), s.deleteHistory},

		{"GET", "/api/v1/stats/summary", "Statistics", "Totals for a range (from, to in Unix ms; server_id; tz)", false, P(auth.PermStatsView), s.statsSummary},
		{"GET", "/api/v1/stats/timeseries", "Statistics", "Plays and watch time per bucket (bucket=hour|day|week|month; tz)", false, P(auth.PermStatsView), s.statsTimeseries},
		{"GET", "/api/v1/stats/breakdown", "Statistics", "Plays grouped by dimension (user, server, provider, client, device, method, item_type, source_resolution, stream_resolution, video_codec, transcode_reason, hour_of_day, day_of_week, day_hour, outcome)", false, P(auth.PermStatsView), s.statsBreakdown},
		{"GET", "/api/v1/stats/top", "Statistics", "Top media (kind=movie|show|episode|track) by plays, or by sort=watch_time or sort=viewers", false, P(auth.PermStatsView), s.statsTop},
		{"GET", "/api/v1/stats/concurrency", "Statistics", "Peak simultaneous plays per bucket (bucket=hour|day)", false, P(auth.PermStatsView), s.statsConcurrency},

		{"GET", "/api/v1/users", "Users", "Media server users with play totals (server_id, q, person_id, label_id, linked=0|1, sort=activity|plays|watched|name|first_seen with _asc or _desc, or match for the closest to q first, limit, offset)", false, P(auth.PermUsersView), s.listUsers},
		{"GET", "/api/v1/users/{id}", "Users", "User profile: totals, devices, clients, recent plays, labels, linked person (combined totals) and server-side management availability", false, P(auth.PermUsersView), s.getUser},
		{"GET", "/api/v1/users/{id}/addresses", "Users", "IP addresses a media account played from, most recent first, with plays, first and last use, last device and, when geolocation is on, the place; masked like every address, and available=false when hidden from the caller", false, P(auth.PermUsersView), s.userAddresses},
		{"GET", "/api/v1/users/shared-addresses", "Users", "Addresses more than one person played from within the last days (default 30), with up to 50 accounts each (account_count tells how many there are); ones used by both a disabled and an enabled account first (limit, offset). Needs users.view_ip, otherwise available=false", false, P(auth.PermUsersView), s.sharedAddresses},
		{"GET", "/api/v1/users/{id}/shared-addresses", "Users", "Accounts of other people that ever played from the same addresses as this account. Needs users.view_ip, otherwise available=false", false, P(auth.PermUsersView), s.userNeighbours},
		{"GET", "/api/v1/libraries", "Libraries", "Libraries and item counts (server_id)", false, P(auth.PermLibrariesView), s.listLibraries},
		{"GET", "/api/v1/devices", "Devices", "Client devices seen in playback (server_id)", false, P(auth.PermUsersView), s.listDevices},

		{"GET", "/api/v1/notifications/triggers", "Notifications", "Notification triggers with template fields, conditions and defaults; unavailable triggers carry a reason; agents and probe checks rules can be limited to", false, P(auth.PermNotificationsView), s.notifTriggers},
		{"GET", "/api/v1/notifications/channel-kinds", "Notifications", "Channel types and their settings (secret settings are marked)", false, P(auth.PermNotificationsView), s.notifKinds},
		{"GET", "/api/v1/notifications/channels", "Notifications", "List notification channels (secrets are never returned)", false, P(auth.PermNotificationsView), s.listNotifChannels},
		{"POST", "/api/v1/notifications/channels", "Notifications", "Create a notification channel", false, P(auth.PermNotificationsManage), s.createNotifChannel},
		{"GET", "/api/v1/notifications/channels/{id}", "Notifications", "Get a notification channel", false, P(auth.PermNotificationsView), s.getNotifChannel},
		{"PATCH", "/api/v1/notifications/channels/{id}", "Notifications", "Replace a channel's settings; empty secret fields keep the stored value", false, P(auth.PermNotificationsManage), s.updateNotifChannel},
		{"DELETE", "/api/v1/notifications/channels/{id}", "Notifications", "Delete a notification channel", false, P(auth.PermNotificationsManage), s.deleteNotifChannel},
		{"POST", "/api/v1/notifications/channels/{id}/test", "Notifications", "Send a labelled test message now (optional trigger and template)", false, P(auth.PermNotificationsManage), s.testNotifChannel},
		{"GET", "/api/v1/notifications/rules", "Notifications", "List notification rules", false, P(auth.PermNotificationsView), s.listNotifRules},
		{"POST", "/api/v1/notifications/rules", "Notifications", "Create a notification rule", false, P(auth.PermNotificationsManage), s.createNotifRule},
		{"GET", "/api/v1/notifications/rules/{id}", "Notifications", "Get a notification rule", false, P(auth.PermNotificationsView), s.getNotifRule},
		{"PATCH", "/api/v1/notifications/rules/{id}", "Notifications", "Replace a notification rule", false, P(auth.PermNotificationsManage), s.updateNotifRule},
		{"DELETE", "/api/v1/notifications/rules/{id}", "Notifications", "Delete a notification rule", false, P(auth.PermNotificationsManage), s.deleteNotifRule},
		{"POST", "/api/v1/notifications/preview", "Notifications", "Render a template against a sample event; sends nothing", false, P(auth.PermNotificationsView), s.previewNotif},
		{"GET", "/api/v1/notifications/deliveries", "Notifications", "Delivery log, newest first (rule_id, channel_id, status, before, limit)", false, P(auth.PermNotificationsView), s.listNotifDeliveries},
		{"GET", "/api/v1/notifications/inbox", "Notifications", "In-app notifications for the current account (unread=1, before, limit)", false, P(auth.PermNotificationsView), s.listInbox},
		{"POST", "/api/v1/notifications/inbox/read", "Notifications", "Mark in-app notifications read (ids or all: true)", false, P(auth.PermNotificationsView), s.markInboxRead},

		{"GET", "/api/v1/backups", "Backups", "List database backups", false, P(auth.PermSettingsManage), s.listBackups},
		{"POST", "/api/v1/backups", "Backups", "Create and verify a backup now", false, P(auth.PermSettingsManage), s.createBackup},
		{"GET", "/api/v1/backups/{name}", "Backups", "Download a backup file", false, P(auth.PermSettingsManage), s.downloadBackup},
		{"DELETE", "/api/v1/backups/{name}", "Backups", "Delete a backup file", false, P(auth.PermSettingsManage), s.deleteBackup},

		{"GET", "/api/v1/openapi.json", "System", "This OpenAPI document", false, nil, s.openapi},
	}
	rt = append(rt, s.privacyRoutes()...)
	rt = append(rt, s.geoRoutes()...)
	rt = append(rt, s.reportRoutes()...)
	rt = append(rt, s.integrationRoutes()...)
	rt = append(rt, s.ruleRoutes()...)
	rt = append(append(rt, s.diagnosticsRoutes()...), s.incidentsRoutes()...)
	rt = append(rt, s.importRoutes()...)
	rt = append(rt, s.infraRoutes()...)
	rt = append(rt, s.pushRoutes()...)
	rt = append(rt, s.dashboardRoutes()...)
	rt = append(rt, s.peopleRoutes()...)
	rt = append(append(rt, s.whmcsRoutes()...), s.badgeRoutes()...)
	rt = append(rt, s.libraryRoutes()...)
	rt = append(append(rt, s.requestRoutes()...), s.haRoutes()...)
	return rt
}

func (s *Server) routes() {
	for _, rt := range s.table() {
		pattern := rt.method + " " + rt.path
		if rt.public {
			s.mux.Handle(pattern, s.public(rt.h))
		} else {
			s.mux.Handle(pattern, s.authed(rt.h, rt.perms...))
		}
	}
	s.mux.Handle("GET /healthz", http.HandlerFunc(s.healthz))
	s.mux.Handle("GET /metrics", http.HandlerFunc(s.metricsEndpoint))
	// Unknown API paths get JSON 404s; everything else goes to the UI.
	s.mux.Handle("/api/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "No such API endpoint.", "")
	}))
	if s.UI != nil {
		s.mux.Handle("/", s.UI)
	}
}
