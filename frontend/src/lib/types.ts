// Types mirroring the Waywatch backend JSON contract (internal/api, internal/
// sessions, internal/providers, internal/servers, internal/auth).
// Timestamps from the database are Unix ms; Go time.Time fields arrive as
// RFC 3339 strings. Use toMs() from format.ts to read either.

export type Timestamp = number | string;

export type ProviderKind = 'emby' | 'jellyfin' | 'plex' | 'silo';
export type PlayMethod = 'direct_play' | 'direct_stream' | 'transcode' | 'unknown';
export type PlayState = 'playing' | 'paused' | 'unknown';
export type ItemType =
	| 'movie'
	| 'episode'
	| 'track'
	| 'audiobook'
	| 'video'
	| 'livetv'
	| 'other';
export type Outcome = 'completed' | 'abandoned' | 'interrupted' | 'estimated' | 'unknown';

export type Permission =
	| '*'
	| 'activity.view'
	| 'history.view'
	| 'history.delete'
	| 'history.import'
	| 'users.view'
	| 'users.view_ip'
	| 'users.manage'
	| 'libraries.view'
	| 'stats.view'
	| 'servers.view'
	| 'servers.manage'
	| 'diagnostics.run'
	| 'incidents.view'
	| 'incidents.manage'
	| 'streams.terminate'
	| 'streams.message'
	| 'notifications.view'
	| 'notifications.manage'
	| 'reports.view'
	| 'reports.manage'
	| 'rules.view'
	| 'rules.manage'
	| 'infrastructure.manage'
	| 'settings.manage'
	| 'accounts.manage'
	| 'audit.view'
	| 'metrics.view'
	| 'integrations.view'
	| 'integrations.manage';

export interface Principal {
	id: number;
	username: string;
	role: string;
	permissions: Permission[];
	server_scope: number[] | null;
	via_token: boolean;
	mfa_pending: boolean;
	totp_enabled?: boolean;
}

export interface MeResponse {
	account: Principal;
	csrf_token: string;
}

export interface SetupStatus {
	setup_required: boolean;
	version: string;
	/** Name of the single sign-on provider; empty when there is none. */
	sso_name?: string;
}

export interface Health {
	status: 'ok' | 'degraded';
	version: string;
}

// ---------------------------------------------------------------- servers

export type Capability =
	| 'sessions'
	| 'realtime_events'
	| 'transcode_details'
	| 'hw_accel_info'
	| 'transcode_speed'
	| 'remote_address'
	| 'stop_playback'
	| 'send_message'
	| 'users'
	| 'user_management'
	| 'devices'
	| 'libraries'
	| 'library_counts'
	| 'recently_added'
	| 'library_items'
	| 'images'
	| 'scheduled_tasks'
	| 'activity_log'
	| 'history_import'
	| 'client_buffering';

export type Support = 'native' | 'plugin' | 'plugin_missing' | 'agent' | 'unavailable' | 'unknown';

export interface CapabilityStatus {
	support: Support;
	note?: string;
}

export type Capabilities = Partial<Record<Capability, CapabilityStatus>>;

export interface Server {
	id: number;
	name: string;
	provider: ProviderKind;
	url: string;
	tls_skip_verify: boolean;
	has_ca_cert: boolean;
	enabled: boolean;
	remote_id: string;
	remote_name: string;
	version: string;
	capabilities: Capabilities;
	status: string; // online, offline, unknown
	status_message: string;
	last_seen_at: number | null;
	status_changed_at: number | null;
	created_at: number;
	local_db_path?: string;
	local_db_secret?: boolean; // a PostgreSQL connection is saved (encrypted)
	local_db_redacted?: string; // that URL without its password
	max_streams?: number; // entered by an administrator; 0 = no limit
	max_video_transcodes?: number;
}

export interface LocalDbTestResult {
	ok: boolean;
	message: string;
	tables_found?: number;
}

export interface ServerInput {
	name: string;
	provider: ProviderKind;
	url: string;
	api_key: string;
	tls_skip_verify: boolean;
	ca_cert_pem?: string | null;
	enabled?: boolean;
}

export interface ServerInfo {
	id: string;
	name: string;
	version: string;
	product: string;
	operating_system?: string;
}

export interface TestStep {
	name: string;
	ok: boolean;
	message: string;
	hint?: string;
}

export interface TestResult {
	ok: boolean;
	provider?: ProviderKind;
	detected: boolean;
	info?: ServerInfo;
	capabilities?: Capabilities;
	steps: TestStep[];
}

export interface ServerChecks {
	server_id: number;
	hours: number;
	checks: number;
	successful: number;
	uptime_pct: number | null;
	avg_latency_ms: number | null;
	definition: string;
}

// ---------------------------------------------------------------- live

export interface MediaItem {
	id: string;
	type: ItemType;
	title: string;
	series_title?: string;
	season_number?: number;
	episode_number?: number;
	year?: number;
	duration_ms?: number;
	library_id?: string;
	image_item_id?: string;
	added_at?: string;
}

export interface StreamInfo {
	container?: string;
	video_codec?: string;
	audio_codec?: string;
	width?: number;
	height?: number;
	bitrate?: number;
	framerate?: number;
	hdr?: string;
	audio_channels?: number;
	subtitle_codec?: string;
}

export interface TranscodeInfo {
	video_decision?: string;
	audio_decision?: string;
	reasons?: string[];
	hw_accel?: string;
	framerate?: number;
	speed?: number;
	progress?: number;
	cpu_usage?: number;
}

export interface LiveSession {
	id: string;
	user_id: string;
	user_name: string;
	/** The profile inside the account, on servers that have them (Silo). */
	profile_name?: string;
	/** The quality part of the played file's name, when the server reports it. */
	release?: string;
	device_id: string;
	device_name: string;
	client: string;
	client_version?: string;
	remote_address?: string;
	is_remote?: boolean;
	last_activity?: string;
	item: MediaItem;
	state: PlayState;
	position_ms: number;
	/** When the server last received position_ms from the player, if known. */
	position_at?: string;
	method: PlayMethod;
	source: StreamInfo;
	output?: StreamInfo;
	output_last_reported?: boolean;
	transcode?: TranscodeInfo;
	subtitle_burn_in?: boolean;
	server_id: number;
	server_name: string;
	provider: ProviderKind;
	play_id?: number;
	/** Waywatch's id of the user, once the play is stored. */
	media_user_id?: number;
	started_at?: string;
	watched_ms: number;
	paused_ms: number;
	stall_suspected: boolean;
}

export interface ServerSnapshot {
	server_id: number;
	server_name: string;
	provider: ProviderKind;
	status: string;
	message?: string;
	observed_at?: string;
	realtime: boolean;
	sessions: LiveSession[] | null;
}

export interface SessionsResponse {
	servers: ServerSnapshot[];
	generated_at: string;
}

export interface PlaySummary {
	play_id: number;
	server_id: number;
	server_name: string;
	media_user_id?: number;
	user_name: string;
	profile_name?: string;
	title: string;
	series_title?: string;
	item_type: string;
	client: string;
	device_name: string;
	method: string;
	watched_ms: number;
	outcome?: string;
	completion_pct?: number;
}

// ---------------------------------------------------------------- history

export interface HistoryRow {
	id: number;
	server_id: number;
	server_name: string;
	provider: ProviderKind;
	media_user_id: number | null;
	user_name: string;
	profile_name?: string;
	item_id: string;
	item_type: ItemType;
	title: string;
	series_title: string;
	season_number: number | null;
	episode_number: number | null;
	year: number | null;
	client: string;
	device_name: string;
	ip_address?: string;
	started_at: number;
	stopped_at: number | null;
	media_duration_ms: number | null;
	watched_ms: number;
	paused_ms: number;
	completion_pct: number | null;
	play_method: PlayMethod;
	video_decision: string;
	audio_decision: string;
	transcode_reasons: string[] | null;
	source_resolution: string;
	stream_resolution: string;
	source_video_codec: string;
	stream_video_codec: string;
	est_bytes: number | null;
	state: string;
	outcome: Outcome | null;
	end_reason: string;
	source: string;
}

export interface HistoryList {
	total: number;
	limit: number;
	offset: number;
	items: HistoryRow[];
}

export interface PlayEvent {
	ts: number;
	kind: string;
	position_ms: number | null;
	details: Record<string, unknown> | null;
}

export interface HistoryDetail {
	play: HistoryRow;
	events: PlayEvent[];
}

// ---------------------------------------------------------------- stats

export interface StatsSummary {
	plays: number;
	watched_ms: number;
	paused_ms: number;
	unique_users: number;
	direct_play: number;
	direct_stream: number;
	transcode: number;
	unknown_method: number;
	est_bytes: number;
	completed: number;
	abandoned: number;
	from: number;
	to: number;
}

export type Bucket = 'hour' | 'day' | 'week' | 'month';

export interface TimeseriesPoint {
	t: number;
	plays: number;
	watched_ms: number;
	direct_play: number;
	direct_stream: number;
	transcode: number;
}

export interface Timeseries {
	bucket: Bucket;
	points: TimeseriesPoint[];
}

export type Dimension =
	| 'user'
	| 'server'
	| 'provider'
	| 'client'
	| 'device'
	| 'method'
	| 'item_type'
	| 'source_resolution'
	| 'stream_resolution'
	| 'video_codec'
	| 'transcode_reason'
	| 'hour_of_day'
	| 'day_of_week'
	| 'outcome';

export interface BreakdownItem {
	key: string;
	label: string;
	plays: number;
	watched_ms: number;
}

export interface Breakdown {
	dimension: Dimension;
	items: BreakdownItem[];
}

export interface TopItem {
	server_id: number;
	item_id: string;
	image_item_id?: string;
	title: string;
	series_title?: string;
	plays: number;
	watched_ms: number;
	users: number;
}

export type TopRank = 'watch_time' | 'plays' | 'viewers';

export interface TopList {
	items: TopItem[];
}

export interface ConcurrencyPoint {
	t: number;
	peak: number;
}

export interface Concurrency {
	points: ConcurrencyPoint[];
}

// ---------------------------------------------------------------- users, libraries, devices

export interface MediaUser {
	id: number;
	server_id: number;
	server_name: string;
	provider: ProviderKind;
	remote_id: string;
	name: string;
	is_admin: boolean;
	is_disabled: boolean;
	plays: number;
	watched_ms: number;
	last_activity_at: number | null;
	first_seen_at: number | null;
}

export interface UserList {
	total: number;
	items: MediaUser[];
}

export interface UserProfile {
	user: MediaUser;
	stats: {
		plays: number;
		watched_ms: number;
		transcode_pct: number | null;
		est_bytes: number | null;
		completed: number;
	};
	devices: { name: string; client: string; plays: number }[];
	clients: { label: string; plays: number }[];
	recent: HistoryRow[];
}

export interface Library {
	id: number;
	server_id: number;
	server_name: string;
	remote_id: string;
	name: string;
	kind: string;
	item_count: number | null;
	updated_at: number | null;
}

export interface Device {
	id: number;
	server_id: number;
	server_name: string;
	remote_id: string;
	name: string;
	client: string;
	app_version: string;
	last_user_id: number | null;
	last_user_name: string;
	first_seen_at: number | null;
	last_seen_at: number | null;
	plays: number;
}

// ---------------------------------------------------------------- accounts

export interface ApiToken {
	id: number;
	name: string;
	prefix: string;
	scopes: Permission[];
	created_at: number;
	expires_at: number | null;
	last_used_at: number | null;
}

export interface PermissionInfo {
	permission: Permission;
	description: string;
}

export interface Account {
	id: number;
	username: string;
	role: string;
	role_id: number;
	server_scope: number[] | null;
	totp_enabled: boolean;
	disabled: boolean;
	created_at: number;
	last_login_at: number | null;
}

export interface Role {
	id: number;
	name: string;
	description: string;
	builtin: boolean;
	permissions: Permission[];
	/** How many accounts have the role. */
	accounts: number;
}

export interface AuditEntry {
	id: number;
	ts: number;
	actor: string;
	action: string;
	target: string;
	details: Record<string, unknown> | null;
	ip: string;
}

// ---------------------------------------------------------------- backups

export interface Backup {
	name: string;
	size_bytes: number;
	created_at: Timestamp;
}

export interface BackupList {
	items: Backup[];
	note?: string;
	/** New backups are encrypted with a passphrase. */
	encrypted?: boolean;
	/** The S3 folder backups are copied to; null when none is set. */
	offsite?: { target: string; uploading: boolean; last_name?: string; last_at?: Timestamp; error?: string } | null;
}

// ---------------------------------------------------------------- two-factor

export interface TotpSetup {
	secret: string;
	otpauth_url: string;
}

export interface TotpConfirm {
	recovery_codes: string[];
	note?: string;
}
