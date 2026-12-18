// Types for streaming diagnostics, endpoint tests, incidents, uptime and the
// public status page. They mirror the JSON of internal/diagnostics and
// internal/incidents.

// ---------------------------------------------------------------- diagnostics

export type Confidence = 'confirmed' | 'likely' | 'suspected';
export type FindingSeverity = 'info' | 'warning' | 'problem';

export interface Evidence {
	label: string;
	value: string;
	source: string;
	ts?: number;
}

export interface Finding {
	code: string;
	category: string;
	title: string;
	severity: FindingSeverity;
	confidence: Confidence;
	summary: string;
	caveat?: string;
	evidence: Evidence[];
	play_ids?: number[];
	server_id?: number;
}

export interface DiagPlay {
	id: number;
	server_id: number;
	server_name: string;
	user_name: string;
	title: string;
	series_title: string;
	item_type: string;
	client: string;
	client_version: string;
	device_name: string;
	is_remote: boolean | null;
	started_at: number;
	stopped_at: number | null;
	last_seen_at: number;
	state: string;
	outcome: string | null;
	end_reason: string;
	play_method: string;
	video_decision: string;
	audio_decision: string;
	transcode_reasons: string[] | null;
	hw_accel: string;
	container: string;
	source_video_codec: string;
	source_audio_codec: string;
	source_height: number | null;
	source_bitrate: number | null;
	stream_video_codec: string;
	stream_audio_codec: string;
	stream_height: number | null;
	stream_bitrate: number | null;
	subtitle_codec: string;
	subtitle_burn_in: boolean | null;
	watched_ms: number;
	source: string;
}

export interface TranscoderSamples {
	first_ts: number;
	last_ts: number;
	samples: number;
	speed_samples: number;
	slow_samples: number;
	min_speed: number | null;
	avg_speed: number | null;
	slow_first_ts: number | null;
	slow_last_ts: number | null;
	lead_samples: number;
	min_lead_ms: number | null;
	max_cpu: number | null;
	hw_accel: string;
}

export type TimelineSource = 'play' | 'server_check' | 'incident' | 'maintenance' | 'transcoder';

export interface TimelineItem {
	ts: number;
	source: TimelineSource;
	kind: string;
	label: string;
	detail?: string;
	severity: FindingSeverity;
	data?: Record<string, unknown>;
}

export interface PlayDiagnosis {
	play: DiagPlay;
	findings: Finding[];
	timeline: TimelineItem[];
	transcoder: TranscoderSamples | null;
	checks: { total: number; failed: number; observed_from: string };
	generated_at: number;
}

export interface FlaggedPlay {
	id: number;
	server_id: number;
	server_name: string;
	started_at: number;
	user_name: string;
	title: string;
	series_title: string;
	client: string;
	device_name: string;
	play_method: string;
	codes: string[];
	severity: FindingSeverity;
}

export interface ServerAvailability {
	server_id: number;
	server_name: string;
	checks: number;
	failed: number;
	incidents: number;
	interrupted_plays: number;
}

export interface DiagOverview {
	from: number;
	to: number;
	summary: {
		plays: number;
		converted: number;
		with_suspected_stalls: number;
		slow_transcodes: number;
		interrupted_by_server: number;
		with_transcoder_samples: number;
		truncated: boolean;
	};
	findings: Finding[];
	flagged_plays: FlaggedPlay[];
	availability: ServerAvailability[];
	observed_from: string;
}

// ---------------------------------------------------------------- endpoint tests

export interface EndpointLimits {
	max_bytes: number;
	max_seconds: number;
	parallel: number;
	max_mbps: number;
}

export interface LimitsInfo {
	default: EndpointLimits;
	maximum: EndpointLimits;
	kinds: string[];
	private_targets_allowed: boolean;
	observed_from: string;
}

export interface ResultSummary {
	id: number;
	ts: number;
	ok: boolean;
	result?: EndpointResult;
}

export interface Endpoint {
	id: number;
	server_id: number;
	label: string;
	kind: string;
	url: string;
	test_path: string;
	limits: EndpointLimits;
	allow_private: boolean;
	created_at: number;
	updated_at: number;
	last_result: ResultSummary | null;
}

export interface EndpointInput {
	server_id: number;
	label: string;
	kind: string;
	url: string;
	test_path: string;
	limits: EndpointLimits;
}

export interface Transfer {
	streams: number;
	bytes: number;
	ms: number;
	mbps: number;
	stopped_by: 'complete' | 'byte_limit' | 'time_limit' | 'error' | string;
	capped_by_bandwidth_limit: boolean;
	overlaps_single: boolean;
	error?: string;
}

export interface CacheProbe {
	status: number;
	ttfb_ms: number;
	cache_status?: string;
	/** Header the cache status was read from ("age" when only Age said it). */
	cache_header?: string;
	/** hit, revalidated, miss, uncacheable, other; empty when no header said anything. */
	cache_class?: string;
	age?: string;
	error?: string;
}

export interface EndpointResult {
	started_at: number;
	duration_ms: number;
	ok: boolean;
	observed_from: string;
	note: string;
	dns?: { ms: number | null; addresses: string[] | null; error?: string };
	connect?: { ms: number; address: string; error?: string; blocked: boolean };
	tls?: {
		ms: number;
		version?: string;
		cipher?: string;
		alpn?: string;
		verified: boolean;
		verify_error?: string;
		certificate?: {
			subject: string;
			issuer: string;
			not_after: number;
			days_left: number;
			dns_names: string[] | null;
			read_without_verification: boolean;
		};
	};
	http?: {
		status: number;
		proto: string;
		ttfb_ms: number;
		server_ms: number;
		headers: Record<string, string> | null;
		cdn?: { provider?: string; pop?: string; cache_status?: string; evidence: string[] | null };
		redirect?: string;
		error?: string;
	};
	range?: {
		supported: boolean;
		status: number;
		accept_ranges?: string;
		content_range?: string;
		total_bytes?: number;
		error?: string;
	};
	cache?: { first: CacheProbe | null; second: CacheProbe | null; verdict?: string; note: string };
	throughput?: { single?: Transfer; parallel?: Transfer; note: string };
	limits: EndpointLimits;
	bytes_total: number;
	requests?: number;
	failed_requests?: number;
	errors: string[] | null;
}

// ---------------------------------------------------------------- incidents

export type IncidentSeverity = 'minor' | 'major' | 'critical';
export type IncidentStatus = 'open' | 'resolved';

export interface IncidentUpdate {
	id: number;
	incident_id: number;
	ts: number;
	kind: 'opened' | 'note' | 'resolved' | 'recovered' | 'reopened' | string;
	author: string;
	body: string;
	public: boolean;
	evidence: Record<string, unknown>;
}

export interface Incident {
	id: number;
	title: string;
	severity: IncidentSeverity;
	status: IncidentStatus;
	origin: 'automatic' | 'manual';
	source: string;
	region: string;
	started_at: number;
	resolved_at: number | null;
	duration_ms: number;
	public: boolean;
	public_title: string;
	reopen_count: number;
	created_by: string;
	created_at: number;
	updated_at: number;
	server_ids: number[];
	updates?: IncidentUpdate[];
}

export interface MaintenanceWindow {
	id: number;
	title: string;
	description: string;
	starts_at: number;
	ends_at: number;
	server_ids: number[] | null;
	public: boolean;
	created_by: string;
	created_at: number;
	updated_at: number;
	state: 'scheduled' | 'active' | 'ended';
}

export interface UptimeSpan {
	up_ms: number;
	down_ms: number;
	maintenance_ms: number;
	no_data_ms: number;
	checks: number;
	failed: number;
	uptime_pct: number | null;
}

export interface UptimeDay {
	day: string;
	uptime_pct: number | null;
	up_ms: number;
	down_ms: number;
	maintenance_ms: number;
	checks: number;
}

export interface ServerUptime {
	server_id: number;
	name: string;
	enabled: boolean;
	status: string;
	uptime: { server_id: number; windows: Record<string, UptimeSpan>; days: UptimeDay[] };
	open_incident: { id: number; title: string; severity: IncidentSeverity; started_at: number } | null;
}

export interface UptimeResponse {
	servers: ServerUptime[];
	days: number;
	observed_from: string;
	definition: string;
}

// ---------------------------------------------------------------- status page

export interface StatusComponent {
	server_id: number;
	display_name: string;
}

export interface StatusPageConfig {
	enabled: boolean;
	title: string;
	description: string;
	footer: string;
	accent_color: string;
	components: StatusComponent[];
	show_uptime: boolean;
	publish_automatic: boolean;
	history_days: number;
}

export type PublicState = 'operational' | 'degraded' | 'outage' | 'maintenance' | 'unknown';

export interface PublicStatus {
	title: string;
	description: string;
	footer: string;
	accent_color: string;
	generated_at: number;
	overall: PublicState;
	show_uptime: boolean;
	components: {
		name: string;
		status: PublicState;
		uptime?: Record<string, number | null>;
		days?: { day: string; uptime_pct: number | null; maintenance: boolean }[];
	}[];
	active_incidents: PublicIncident[];
	recent_incidents: PublicIncident[];
	maintenance: {
		title: string;
		description: string;
		starts_at: number;
		ends_at: number;
		state: 'scheduled' | 'active' | 'ended';
		affected: string[] | null;
	}[];
	history_days: number;
	note: string;
}

export interface PublicIncident {
	title: string;
	severity: IncidentSeverity;
	status: IncidentStatus;
	started_at: number;
	resolved_at: number | null;
	affected: string[] | null;
	updates: { ts: number; kind: string; body: string }[] | null;
}
