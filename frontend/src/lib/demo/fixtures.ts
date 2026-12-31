// Synthetic data for the static demo build (VITE_DEMO=1). Everything here is
// invented: no real people, servers or media. The data is generated from a
// fixed seed relative to a "now" timestamp, so the same call always gives the
// same shape and tests can pin the clock.

import type {
	HistoryRow,
	ItemType,
	LiveSession,
	MediaUser,
	Outcome,
	PlayMethod,
	ProviderKind,
	Server,
	StreamInfo
} from '../types.ts';

export const DAY = 86_400_000;
export const HOUR = 3_600_000;

/** Small deterministic PRNG (mulberry32). */
export function rng(seed: number): () => number {
	let a = seed >>> 0;
	return () => {
		a = (a + 0x6d2b79f5) >>> 0;
		let t = a;
		t = Math.imul(t ^ (t >>> 15), t | 1);
		t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
		return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
	};
}

export interface DemoItem {
	id: string;
	server_id: number;
	type: ItemType;
	title: string;
	series_title: string;
	season: number | null;
	episode: number | null;
	year: number;
	duration_ms: number;
	library: string;
	resolution: string;
	codec: string;
	hdr: string;
	size_bytes: number;
	added_at: number;
}

export interface DemoPerson {
	id: number;
	name: string;
	notes: string;
	user_ids: number[];
}

export interface DemoData {
	now: number;
	servers: Server[];
	users: MediaUser[];
	people: DemoPerson[];
	items: DemoItem[];
	history: HistoryRow[];
	slots: LiveSlot[];
	t0: number;
}

export interface LiveSlot {
	user_id: number;
	item_id: string;
	device: { id: string; name: string; client: string; version: string; remote: boolean; ip: string };
	method: PlayMethod;
	/** Playhead (ms) at t0. */
	pos0: number;
	paused: boolean;
	transcode?: { reasons: string[]; hw: string; speed: number; fps: number; cpu: number; out: StreamInfo; burn: boolean };
}

const SERVERS: { name: string; provider: ProviderKind; version: string; os: string }[] = [
	{ name: 'Atlas (Plex)', provider: 'plex', version: '1.41.3', os: 'Linux' },
	{ name: 'Harbor (Jellyfin)', provider: 'jellyfin', version: '10.10.3', os: 'Linux' },
	{ name: 'Garage (Emby)', provider: 'emby', version: '4.8.10', os: 'Windows' }
];

const USER_NAMES: { name: string; server: number; admin?: boolean }[] = [
	{ name: 'marlowe', server: 1, admin: true },
	{ name: 'juno', server: 1 },
	{ name: 'ferris', server: 1 },
	{ name: 'tamsin', server: 1 },
	{ name: 'oriel', server: 1 },
	{ name: 'marlowe', server: 2, admin: true },
	{ name: 'juno', server: 2 },
	{ name: 'bram', server: 2 },
	{ name: 'quill', server: 2 },
	{ name: 'sable', server: 2 },
	{ name: 'wren', server: 3 },
	{ name: 'tamsin', server: 3 },
	{ name: 'cyprian', server: 3 }
];

// The first seven are the Blender open movies (Creative Commons), so their
// posters in ./posters are real; see docs/development.md for credits. The rest
// get generated artwork.
const MOVIES: [string, number, number][] = [
	['Big Buck Bunny', 2008, 10],
	['Sintel', 2010, 15],
	['Tears of Steel', 2012, 12],
	['Elephants Dream', 2006, 11],
	['Cosmos Laundromat', 2015, 12],
	['Spring', 2019, 8],
	['Charge', 2022, 4],
	['Midnight at the Observatory', 2023, 115],
	['Copper Hollow', 2017, 101],
	['The Understudy', 2015, 98],
	['Driftwood Kings', 2012, 136],
	['Seven Windows', 2024, 112]
];

const SHOWS: [string, number, number, number][] = [
	['Harbor Lights', 2020, 3, 8],
	['The Cartographers', 2022, 2, 10],
	['Static Bloom', 2019, 4, 6],
	['Night Shift Orchard', 2021, 2, 8],
	['Kestrel Row', 2018, 3, 9]
];

const EPISODE_TITLES = [
	'Low Tide', 'The Second Letter', 'Open Water', 'Borrowed Time', 'Signal Fade', 'Cold Open',
	'The Long Way Round', 'Half Light', 'Ashes and Orchids', 'Homecoming'
];

const DEVICES: { name: string; client: string; version: string; remote: boolean }[] = [
	{ name: 'Living Room TV', client: 'Android TV', version: '9.4.1', remote: false },
	{ name: 'Bedroom Roku', client: 'Roku', version: '11.5', remote: false },
	{ name: "Juno's iPhone", client: 'iOS', version: '8.2', remote: true },
	{ name: 'Office Laptop', client: 'Chrome', version: '131', remote: true },
	{ name: 'Fire Stick', client: 'Fire TV', version: '7.1', remote: false },
	{ name: 'Apple TV', client: 'tvOS', version: '17.2', remote: false },
	{ name: 'Tablet', client: 'Android', version: '9.3', remote: true }
];

const PUB_IPS = ['203.0.113.24', '198.51.100.77', '203.0.113.150', '198.51.100.9'];

function pick<T>(r: () => number, xs: readonly T[]): T {
	return xs[Math.floor(r() * xs.length)]!;
}

export function buildServers(now: number): Server[] {
	return SERVERS.map((s, i) => ({
		id: i + 1,
		name: s.name,
		provider: s.provider,
		url: `https://${s.provider}.example.invalid`,
		tls_skip_verify: false,
		has_ca_cert: false,
		enabled: true,
		remote_id: `demo-${i + 1}`,
		remote_name: s.name,
		version: s.version,
		capabilities: {
			sessions: { support: 'native' },
			realtime_events: { support: 'native' },
			transcode_details: { support: 'native' },
			remote_address: { support: 'native' },
			users: { support: 'native' },
			libraries: { support: 'native' },
			library_counts: { support: 'native' },
			library_items: { support: 'native' },
			images: { support: 'native' },
			stop_playback: { support: 'native' },
			send_message: { support: 'native' },
			scheduled_tasks: { support: 'native' },
			devices: s.provider === 'plex' ? { support: 'unavailable', note: 'The Plex Media Server API reference documents no device list.' } : { support: 'native' },
			activity_log: s.provider === 'plex' ? { support: 'unavailable', note: 'Plex has no activity log endpoint in its API reference.' } : { support: 'native' }
		},
		status: 'online',
		status_message: '',
		last_seen_at: now - 4_000,
		status_changed_at: now - 11 * DAY,
		created_at: now - 120 * DAY,
		max_streams: [3, 6, 6][i],
		max_video_transcodes: [3, 3, 0][i]
	}));
}

function buildItems(now: number): DemoItem[] {
	const r = rng(7);
	const items: DemoItem[] = [];
	let n = 0;
	for (const server_id of [1, 2, 3]) {
		MOVIES.forEach(([title, year, min], i) => {
			if (server_id === 3 && i % 2) return;
			items.push({
				id: `m${server_id}-${i}`,
				server_id,
				type: 'movie',
				title,
				series_title: '',
				season: null,
				episode: null,
				year,
				duration_ms: min * 60_000,
				library: 'Movies',
				resolution: pick(r, ['4K', '1080p', '1080p', '720p']),
				codec: pick(r, ['hevc', 'h264', 'h264']),
				hdr: r() < 0.25 ? 'HDR10' : '',
				size_bytes: Math.round((4 + r() * 38) * 1e9),
				added_at: now - Math.round(r() * 400) * DAY
			});
			n++;
		});
		SHOWS.forEach(([series, year, seasons, eps], si) => {
			if (server_id === 3 && si % 2) return;
			for (let s = 1; s <= seasons; s++) {
				for (let e = 1; e <= Math.min(eps, 4); e++) {
					items.push({
						id: `e${server_id}-${si}-${s}-${e}`,
						server_id,
						type: 'episode',
						title: EPISODE_TITLES[(si + s * 3 + e) % EPISODE_TITLES.length]!,
						series_title: series,
						season: s,
						episode: e,
						year: year + s - 1,
						duration_ms: (38 + Math.round(r() * 22)) * 60_000,
						library: 'TV Shows',
						resolution: pick(r, ['1080p', '1080p', '720p', '4K']),
						codec: pick(r, ['h264', 'hevc']),
						hdr: '',
						size_bytes: Math.round((0.6 + r() * 3) * 1e9),
						added_at: now - Math.round(r() * 300) * DAY
					});
					n++;
				}
			}
		});
	}
	return items;
}

function buildUsers(now: number): MediaUser[] {
	return USER_NAMES.map((u, i) => ({
		id: i + 1,
		server_id: u.server,
		server_name: SERVERS[u.server - 1]!.name,
		provider: SERVERS[u.server - 1]!.provider,
		remote_id: `u-${i + 1}`,
		name: u.name,
		is_admin: Boolean(u.admin),
		is_disabled: false,
		plays: 0,
		watched_ms: 0,
		last_activity_at: null,
		first_seen_at: now - (60 + i * 9) * DAY
	}));
}

function res(r: string): { w: number; h: number } {
	return r === '4K' ? { w: 3840, h: 2160 } : r === '1080p' ? { w: 1920, h: 1080 } : { w: 1280, h: 720 };
}

function buildHistory(now: number, items: DemoItem[], users: MediaUser[]): HistoryRow[] {
	const r = rng(42);
	const rows: HistoryRow[] = [];
	const hourWeight = [1, 1, 1, 1, 1, 1, 2, 3, 3, 3, 3, 4, 5, 4, 4, 5, 6, 8, 11, 14, 14, 12, 7, 3];
	const total = hourWeight.reduce((a, b) => a + b, 0);
	const pickHour = () => {
		let x = r() * total;
		for (let h = 0; h < 24; h++) {
			x -= hourWeight[h]!;
			if (x <= 0) return h;
		}
		return 20;
	};
	const dayStart = new Date(now);
	dayStart.setUTCHours(0, 0, 0, 0);
	const N = 560;
	for (let id = 1; id <= N; id++) {
		const daysAgo = Math.floor(Math.pow(r(), 1.25) * 75);
		const user = users[Math.floor(Math.pow(r(), 1.6) * users.length)]!;
		const mine = items.filter((it) => it.server_id === user.server_id);
		const item = mine[Math.floor(r() * mine.length)]!;
		let started = dayStart.getTime() - daysAgo * DAY + pickHour() * HOUR + Math.floor(r() * HOUR);
		if (started > now - 5 * 60_000) started -= DAY;
		const pct = r() < 0.62 ? 0.92 + r() * 0.08 : 0.08 + r() * 0.8;
		const watched = Math.round(item.duration_ms * pct);
		const paused = r() < 0.3 ? Math.round(r() * 8 * 60_000) : 0;
		const dev = pick(r, DEVICES);
		const mr = r();
		const method: PlayMethod = mr < 0.55 ? 'direct_play' : mr < 0.72 ? 'direct_stream' : 'transcode';
		const sres = res(item.resolution);
		const outcome: Outcome = pct >= 0.9 ? 'completed' : 'abandoned';
		const transcoded = method === 'transcode';
		rows.push({
			id,
			server_id: user.server_id,
			server_name: user.server_name,
			provider: user.provider,
			media_user_id: user.id,
			user_name: user.name,
			item_id: item.id,
			item_type: item.type,
			title: item.title,
			series_title: item.series_title,
			season_number: item.season,
			episode_number: item.episode,
			year: item.year,
			client: dev.client,
			device_name: dev.name,
			ip_address: dev.remote ? pick(r, PUB_IPS) : '192.168.1.' + (20 + Math.floor(r() * 40)),
			started_at: started,
			stopped_at: started + watched + paused,
			media_duration_ms: item.duration_ms,
			watched_ms: watched,
			paused_ms: paused,
			completion_pct: Math.round(pct * 1000) / 10,
			play_method: method,
			video_decision: transcoded ? 'transcode' : method === 'direct_stream' ? 'copy' : 'direct',
			audio_decision: transcoded && r() < 0.5 ? 'transcode' : method === 'direct_play' ? 'direct' : 'copy',
			transcode_reasons: transcoded ? pick(r, [['Video codec not supported'], ['Bitrate above client limit'], ['Subtitle burn-in'], ['Audio codec not supported']]) : null,
			source_resolution: item.resolution,
			stream_resolution: transcoded && item.resolution === '4K' ? '1080p' : item.resolution,
			source_video_codec: item.codec,
			stream_video_codec: transcoded ? 'h264' : item.codec,
			est_bytes: Math.round((watched / 1000) * (transcoded ? 1.2e6 : sres.w * 1500) / 8),
			state: 'stopped',
			outcome,
			end_reason: 'client_stopped',
			source: 'live'
		});
	}
	rows.sort((a, b) => b.started_at - a.started_at);
	rows.forEach((row, i) => (row.id = rows.length - i));
	// Roll the per-user totals up.
	for (const row of rows) {
		const u = users.find((x) => x.id === row.media_user_id);
		if (!u) continue;
		u.plays++;
		u.watched_ms += row.watched_ms;
		u.last_activity_at = Math.max(u.last_activity_at ?? 0, row.started_at);
	}
	return rows;
}

function buildSlots(items: DemoItem[], users: MediaUser[]): LiveSlot[] {
	const find = (server: number, name: string) => users.find((u) => u.server_id === server && u.name === name)!;
	const dev = (i: number, ip: string) => ({
		id: `dev-${i}`,
		name: DEVICES[i]!.name,
		client: DEVICES[i]!.client,
		version: DEVICES[i]!.version,
		remote: DEVICES[i]!.remote,
		ip
	});
	const min = 60_000;
	return [
		{ user_id: find(1, 'juno').id, item_id: 'm1-0', device: dev(0, '192.168.1.31'), method: 'direct_play', pos0: 41 * min, paused: false },
		{
			user_id: find(1, 'tamsin').id, item_id: 'e1-0-2-3', device: dev(2, '203.0.113.24'), method: 'transcode', pos0: 12 * min, paused: false,
			transcode: { reasons: ['Bitrate above client limit'], hw: 'nvenc', speed: 2.4, fps: 58, cpu: 11, out: { container: 'ts', video_codec: 'h264', audio_codec: 'aac', width: 1280, height: 720, bitrate: 3_800_000 }, burn: false }
		},
		{ user_id: find(2, 'bram').id, item_id: 'm2-4', device: dev(5, '192.168.1.44'), method: 'direct_stream', pos0: 77 * min, paused: false },
		{
			user_id: find(2, 'quill').id, item_id: 'm2-2', device: dev(3, '198.51.100.77'), method: 'transcode', pos0: 23 * min, paused: false,
			transcode: { reasons: ['Video codec not supported', 'Subtitle burn-in'], hw: '', speed: 1.3, fps: 31, cpu: 64, out: { container: 'ts', video_codec: 'h264', audio_codec: 'aac', width: 1920, height: 1080, bitrate: 6_000_000 }, burn: true }
		},
		{ user_id: find(3, 'wren').id, item_id: 'e3-0-1-2', device: dev(4, '192.168.1.52'), method: 'direct_play', pos0: 18 * min, paused: true }
	].filter((s) => items.some((x) => x.id === s.item_id)) as LiveSlot[];
}

export function buildData(now: number): DemoData {
	const servers = buildServers(now);
	const items = buildItems(now);
	const users = buildUsers(now);
	const history = buildHistory(now, items, users);
	const idOf = (server: number, name: string) => users.find((u) => u.server_id === server && u.name === name)!.id;
	const people: DemoPerson[] = [
		{ id: 1, name: 'Marlowe', notes: 'Server owner.', user_ids: [idOf(1, 'marlowe'), idOf(2, 'marlowe')] },
		{ id: 2, name: 'Juno', notes: '', user_ids: [idOf(1, 'juno'), idOf(2, 'juno')] },
		{ id: 3, name: 'Tamsin', notes: 'Watches mostly on the phone.', user_ids: [idOf(1, 'tamsin'), idOf(3, 'tamsin')] }
	];
	return { now, servers, users, people, items, history, slots: buildSlots(items, users), t0: now };
}

/** The sessions on every server at time `now` (playheads advance with time). */
export function liveSessions(d: DemoData, now: number): LiveSession[] {
	const out: LiveSession[] = [];
	d.slots.forEach((slot, i) => {
		const item = d.items.find((x) => x.id === slot.item_id);
		const user = d.users.find((u) => u.id === slot.user_id);
		if (!item || !user) return;
		const elapsed = slot.paused ? 0 : Math.max(0, now - d.t0);
		const pos = (slot.pos0 + elapsed) % item.duration_ms;
		const sres = res(item.resolution);
		const source: StreamInfo = {
			container: 'mkv',
			video_codec: item.codec,
			audio_codec: 'eac3',
			width: sres.w,
			height: sres.h,
			bitrate: item.resolution === '4K' ? 28_000_000 : item.resolution === '1080p' ? 9_500_000 : 4_200_000,
			framerate: 24,
			hdr: item.hdr || undefined,
			audio_channels: 6
		};
		const t = slot.transcode;
		const server = d.servers[item.server_id - 1]!;
		out.push({
			id: `demo-session-${i + 1}`,
			user_id: String(user.id),
			media_user_id: user.id,
			user_name: user.name,
			device_id: slot.device.id,
			device_name: slot.device.name,
			client: slot.device.client,
			client_version: slot.device.version,
			remote_address: slot.device.ip,
			is_remote: slot.device.remote,
			last_activity: new Date(now - 1500).toISOString(),
			item: {
				id: item.id,
				type: item.type,
				title: item.title,
				series_title: item.series_title || undefined,
				season_number: item.season ?? undefined,
				episode_number: item.episode ?? undefined,
				year: item.year,
				duration_ms: item.duration_ms,
				image_item_id: item.id
			},
			state: slot.paused ? 'paused' : 'playing',
			position_ms: pos,
			method: slot.method,
			source,
			output:
				slot.method === 'direct_play'
					? source
					: t
						? t.out
						: { ...source, container: 'mp4', audio_codec: 'aac', bitrate: source.bitrate },
			transcode: t
				? {
						video_decision: 'transcode',
						audio_decision: 'transcode',
						reasons: t.reasons,
						hw_accel: t.hw || undefined,
						framerate: t.fps,
						speed: t.speed,
						progress: Math.min(100, 20 + (pos / item.duration_ms) * 100 + 5),
						cpu_usage: t.cpu
					}
				: slot.method === 'direct_stream'
					? { video_decision: 'copy', audio_decision: 'transcode', reasons: ['Audio codec not supported'] }
					: undefined,
			subtitle_burn_in: t?.burn,
			server_id: server.id,
			server_name: server.name,
			provider: server.provider,
			play_id: 9000 + i,
			started_at: new Date(now - pos).toISOString(),
			watched_ms: pos,
			paused_ms: slot.paused ? 90_000 : 0,
			stall_suspected: false
		});
	});
	return out;
}
