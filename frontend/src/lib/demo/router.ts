// Answers the API calls of the static demo from the synthetic fixtures. Pure
// (no DOM, no fetch), so it can be unit tested. Anything it does not know is a
// 404 "No such API endpoint." that pages already treat as "not available".

import type { Query } from '../api.ts';
import type { AddressUse, Neighbour, SeenAddress, SeenAddresses, SharedAddresses } from '../people.ts';
import type { Item } from '../library.ts';
import { parseSort, sortRows } from '../sort.ts';
import { DAYS } from '../stats.ts';
import type {
	BreakdownItem,
	Dimension,
	HistoryRow,
	Library,
	MediaUser,
	Principal,
	StatsSummary,
	TimeseriesPoint,
	TopItem
} from '../types.ts';
import { DAY, HOUR, buildData, liveSessions, type DemoData, type DemoItem } from './fixtures.ts';
import { hash } from './poster.ts';

export const DEMO_VERSION = '0.1.0-demo';

export interface DemoResponse {
	status: number;
	body: unknown;
}

const ok = (body: unknown): DemoResponse => ({ status: 200, body });
const err = (status: number, code: string, message: string): DemoResponse => ({
	status,
	body: { error: { code, message } }
});

export const ADMIN: Principal = {
	id: 1,
	username: 'demo-admin',
	role: 'admin',
	permissions: ['*'],
	server_scope: null,
	via_token: false,
	mfa_pending: false,
	totp_enabled: false
};

const num = (v: unknown, d: number): number => {
	if (v === '' || v === null || v === undefined) return d;
	const n = typeof v === 'number' ? v : Number(v);
	return Number.isFinite(n) ? n : d;
};
const str = (v: unknown): string => (v === null || v === undefined ? '' : String(v));

function filterHistory(d: DemoData, q: Query): HistoryRow[] {
	if (str(q.short)) return []; // the sample data has no short attempts
	const server = num(q.server_id, 0);
	const user = num(q.user_id, 0);
	const person = num(q.person_id, 0);
	const personUsers = person ? new Set(d.people.find((p) => p.id === person)?.user_ids ?? []) : null;
	const from = num(q.from, -Infinity);
	const to = num(q.to, Infinity);
	const needle = str(q.q).toLowerCase();
	const type = str(q.type);
	const method = str(q.method);
	const outcome = str(q.outcome);
	const provider = str(q.provider);
	return d.history.filter(
		(r) =>
			(!server || r.server_id === server) &&
			(!user || r.media_user_id === user) &&
			(!personUsers || (r.media_user_id !== null && personUsers.has(r.media_user_id))) &&
			(!type || r.item_type === type) &&
			(!method || r.play_method === method) &&
			(!outcome || r.outcome === outcome) &&
			(!provider || r.provider === provider) &&
			r.started_at >= from &&
			r.started_at < to &&
			(!needle || `${r.title} ${r.series_title} ${r.user_name} ${r.device_name}`.toLowerCase().includes(needle))
	);
}

// The user and people lists' sorts, most recently active first by default.
function sortUsers<T extends { name: string; plays: number; watched_ms: number; last_activity_at: number | null }>(xs: T[], sort: unknown): T[] {
	const { key, dir } = parseSort(str(sort), 'activity_desc');
	const by: Record<string, (x: T) => string | number | null> = {
		activity: (x) => x.last_activity_at,
		plays: (x) => x.plays,
		watched: (x) => x.watched_ms,
		name: (x) => x.name
	};
	return sortRows(xs, by[key] ?? by.activity, dir);
}

function summarise(rows: HistoryRow[], from: number, to: number): StatsSummary {
	const s: StatsSummary = {
		plays: rows.length,
		watched_ms: 0,
		paused_ms: 0,
		unique_users: new Set(rows.map((r) => `${r.server_id}:${r.user_name}`)).size,
		direct_play: 0,
		direct_stream: 0,
		transcode: 0,
		unknown_method: 0,
		est_bytes: 0,
		completed: 0,
		abandoned: 0,
		from,
		to
	};
	for (const r of rows) {
		s.watched_ms += r.watched_ms;
		s.paused_ms += r.paused_ms;
		s.est_bytes += r.est_bytes ?? 0;
		if (r.play_method === 'direct_play') s.direct_play++;
		else if (r.play_method === 'direct_stream') s.direct_stream++;
		else if (r.play_method === 'transcode') s.transcode++;
		else s.unknown_method++;
		if (r.outcome === 'completed') s.completed++;
		else if (r.outcome === 'abandoned') s.abandoned++;
	}
	return s;
}

const BUCKET_MS = { hour: HOUR, day: DAY, week: 7 * DAY, month: 30 * DAY } as const;
type BucketName = keyof typeof BUCKET_MS;

const bucketStart = (t: number, b: BucketName): number => Math.floor(t / BUCKET_MS[b]) * BUCKET_MS[b];
const bucketOf = (v: unknown): BucketName => (str(v) in BUCKET_MS ? (str(v) as BucketName) : 'day');

function timeseries(rows: HistoryRow[], b: BucketName, from: number, to: number) {
	const map = new Map<number, TimeseriesPoint>();
	for (let t = bucketStart(from, b); t < to; t += BUCKET_MS[b]) {
		map.set(t, { t, plays: 0, watched_ms: 0, direct_play: 0, direct_stream: 0, transcode: 0 });
	}
	for (const r of rows) {
		const p = map.get(bucketStart(r.started_at, b));
		if (!p) continue;
		p.plays++;
		p.watched_ms += r.watched_ms;
		if (r.play_method === 'direct_play') p.direct_play++;
		else if (r.play_method === 'direct_stream') p.direct_stream++;
		else if (r.play_method === 'transcode') p.transcode++;
	}
	return { bucket: b, points: [...map.values()].sort((x, y) => x.t - y.t) };
}


function dimensionKey(r: HistoryRow, dim: Dimension): [string, string] | null {
	switch (dim) {
		case 'user':
			return [String(r.media_user_id ?? 0), r.user_name];
		case 'server':
			return [String(r.server_id), r.server_name];
		case 'provider':
			return [r.provider, r.provider];
		case 'client':
			return [r.client, r.client];
		case 'device':
			return [r.device_name, r.device_name];
		case 'method':
			return [r.play_method, r.play_method];
		case 'item_type':
			return [r.item_type, r.item_type];
		case 'source_resolution':
			return [r.source_resolution, r.source_resolution];
		case 'stream_resolution':
			return [r.stream_resolution, r.stream_resolution];
		case 'video_codec':
			return [r.stream_video_codec, r.stream_video_codec];
		case 'outcome':
			return r.outcome ? [r.outcome, r.outcome] : null;
		case 'hour_of_day': {
			const h = new Date(r.started_at).getUTCHours();
			return [String(h), `${h}:00`];
		}
		case 'day_of_week': {
			const d = (new Date(r.started_at).getUTCDay() + 6) % 7;
			return [String(d), DAYS[d]!];
		}
		case 'day_hour': {
			const at = new Date(r.started_at);
			const d = (at.getUTCDay() + 6) % 7;
			return [String(d * 24 + at.getUTCHours()), `${DAYS[d]} ${at.getUTCHours()}:00`];
		}
		default:
			return null;
	}
}

function breakdown(rows: HistoryRow[], dim: Dimension, limit: number): BreakdownItem[] {
	const map = new Map<string, BreakdownItem>();
	for (const r of rows) {
		const keys =
			dim === 'transcode_reason'
				? (r.transcode_reasons ?? []).map((x): [string, string] => [x, x])
				: [dimensionKey(r, dim)];
		for (const k of keys) {
			if (!k || !k[0]) continue;
			const it = map.get(k[0]) ?? { key: k[0], label: k[1], plays: 0, watched_ms: 0 };
			it.plays++;
			it.watched_ms += r.watched_ms;
			map.set(k[0], it);
		}
	}
	return [...map.values()].sort((a, b) => b.plays - a.plays || a.key.localeCompare(b.key)).slice(0, limit);
}

function top(rows: HistoryRow[], kind: string, by: string, limit: number): TopItem[] {
	const map = new Map<string, TopItem & { u: Set<string> }>();
	for (const r of rows) {
		if (kind === 'show' ? r.item_type !== 'episode' : r.item_type !== 'movie') continue;
		const key = kind === 'show' ? `${r.server_id}:${r.series_title}` : `${r.server_id}:${r.item_id}`;
		let t = map.get(key);
		if (!t) {
			t = {
				server_id: r.server_id,
				item_id: r.item_id,
				image_item_id: r.item_id,
				title: kind === 'show' ? r.series_title : r.title,
				plays: 0,
				watched_ms: 0,
				users: 0,
				u: new Set()
			};
			map.set(key, t);
		}
		t.plays++;
		t.watched_ms += r.watched_ms;
		t.u.add(r.user_name);
	}
	return [...map.values()]
		.map(({ u, ...t }) => ({ ...t, users: u.size }))
		.sort((a, b) => (by === 'watch_time' ? b.watched_ms - a.watched_ms : by === 'viewers' ? b.users - a.users : 0) || b.plays - a.plays || a.title.localeCompare(b.title))
		.slice(0, limit);
}

function concurrency(rows: HistoryRow[], b: BucketName, from: number, to: number) {
	const size = BUCKET_MS[b];
	const points = [];
	for (let t = bucketStart(from, b); t < to; t += size) {
		let peak = 0;
		for (const r of rows) {
			if (r.started_at >= t + size || (r.stopped_at ?? r.started_at) < t) continue;
			const at = Math.max(t, r.started_at);
			let n = 0;
			for (const o of rows) if (o.started_at <= at && (o.stopped_at ?? o.started_at) >= at) n++;
			if (n > peak) peak = n;
		}
		points.push({ t, peak });
	}
	return { points };
}

function userDetail(d: DemoData, u: MediaUser) {
	const rows = d.history.filter((r) => r.media_user_id === u.id);
	const devices = new Map<string, { name: string; client: string; plays: number }>();
	const clients = new Map<string, number>();
	let transcoded = 0;
	let bytes = 0;
	let completed = 0;
	for (const r of rows) {
		const dv = devices.get(r.device_name) ?? { name: r.device_name, client: r.client, plays: 0 };
		dv.plays++;
		devices.set(r.device_name, dv);
		clients.set(r.client, (clients.get(r.client) ?? 0) + 1);
		if (r.play_method === 'transcode') transcoded++;
		bytes += r.est_bytes ?? 0;
		if (r.outcome === 'completed') completed++;
	}
	return {
		stats: {
			plays: rows.length,
			watched_ms: rows.reduce((n, r) => n + r.watched_ms, 0),
			transcode_pct: rows.length ? Math.round((transcoded / rows.length) * 1000) / 10 : null,
			est_bytes: bytes,
			completed,
			short_plays: 0
		},
		devices: [...devices.values()].sort((a, b) => b.plays - a.plays),
		clients: [...clients].map(([label, plays]) => ({ label, plays })).sort((a, b) => b.plays - a.plays),
		recent: rows.slice(0, 10)
	};
}

const LABELS = [
	{ id: 1, name: 'Family', kind: 'group' as const, color: '#2563eb', description: 'Household accounts.', ids: [1, 2, 6, 7] },
	{ id: 2, name: 'Friends', kind: 'group' as const, color: '#16a34a', description: 'Friends with remote access.', ids: [3, 4, 5, 8, 9, 10] },
	{ id: 3, name: 'Night owl', kind: 'label' as const, color: '#9333ea', description: 'Mostly watches after 10pm.', ids: [2, 4, 9] }
];

function addressUses(d: DemoData): (AddressUse & { address: string })[] {
	const uses = new Map<string, AddressUse & { address: string }>();
	for (const h of d.history) {
		const u = d.users.find((x) => x.id === h.media_user_id);
		if (!u || !h.ip_address || h.ip_address.startsWith('192.168.')) continue;
		const key = `${h.ip_address} ${u.id}`;
		const person = d.people.find((p) => p.user_ids.includes(u.id));
		const a = uses.get(key) ?? {
			address: h.ip_address, id: u.id, server_id: u.server_id, server_name: h.server_name, name: u.name, person_id: person?.id ?? null,
			person_name: person?.name, is_disabled: u.is_disabled, account_since: h.started_at, plays: 0, first_seen: h.started_at, last_seen: 0
		};
		uses.set(key, a);
		a.plays++;
		a.first_seen = a.account_since = Math.min(a.first_seen, h.started_at);
		a.last_seen = Math.max(a.last_seen, h.started_at);
	}
	return [...uses.values()].sort((a, b) => b.last_seen - a.last_seen);
}

const who = (u: AddressUse) => (u.person_id ? -u.person_id : u.id);

function sharedAddresses(d: DemoData, q: Query): SharedAddresses {
	const items = [...Map.groupBy(addressUses(d), (u) => u.address)]
		.map(([address, accounts]) => ({ address, accounts, people: new Set(accounts.map(who)).size, last_seen: accounts[0].last_seen, account_count: accounts.length, mixed: new Set(accounts.map((u) => u.is_disabled)).size > 1 }))
		.filter((a) => a.people > 1);
	const offset = Number(q.offset ?? 0);
	return { available: true, total: items.length, items: items.slice(offset, offset + Number(q.limit ?? 25)) };
}

function neighboursOf(d: DemoData, users: number[]): SharedAddresses<Neighbour> {
	const uses = addressUses(d);
	const own = uses.filter((u) => users.includes(u.id));
	const mine = new Set(own.map((u) => u.address));
	const me = new Set(own.map(who));
	const items = [...Map.groupBy(uses.filter((u) => mine.has(u.address) && !me.has(who(u))), (u) => u.id).values()]
		.map((l) => ({ ...l[0], addresses: l.length }))
		.sort((a, b) => b.addresses - a.addresses || b.last_seen - a.last_seen);
	return { available: true, total: items.length, items };
}

function addressesOf(d: DemoData, users: number[]): SeenAddresses {
	const seen = new Map<string, SeenAddress & { names: Set<string> }>();
	for (const h of d.history) {
		if (!h.ip_address || !h.media_user_id || !users.includes(h.media_user_id)) continue;
		const a = seen.get(h.ip_address) ?? { address: h.ip_address, plays: 0, first_seen: h.started_at, last_seen: 0, devices: 0, names: new Set() };
		seen.set(h.ip_address, a);
		a.plays++;
		a.names.add(h.device_name);
		a.first_seen = Math.min(a.first_seen, h.started_at);
		if (h.started_at >= a.last_seen) {
			a.last_seen = h.started_at;
			a.device = h.device_name;
		}
	}
	const items = [...seen.values()].map(({ names, ...a }) => ({ ...a, devices: names.size })).sort((a, b) => b.last_seen - a.last_seen);
	return { available: true, total: items.length, items };
}

function peopleUsers(d: DemoData) {
	return d.users.map((u) => {
		const p = d.people.find((x) => x.user_ids.includes(u.id));
		return {
			...u,
			person_id: p?.id ?? null,
			person_name: p?.name ?? null,
			labels: LABELS.filter((l) => l.ids.includes(u.id)).map(({ id, name, kind, color }) => ({ id, name, kind, color }))
		};
	});
}

function accountOf(u: MediaUser) {
	return {
		id: u.id,
		server_id: u.server_id,
		server_name: u.server_name,
		provider: u.provider,
		name: u.name,
		is_admin: u.is_admin,
		is_disabled: u.is_disabled,
		plays: u.plays,
		watched_ms: u.watched_ms,
		last_activity_at: u.last_activity_at
	};
}

function personOf(d: DemoData, id: number) {
	const p = d.people.find((x) => x.id === id);
	if (!p) return null;
	const accounts = p.user_ids
		.map((uid) => d.users.find((u) => u.id === uid))
		.filter((u): u is MediaUser => Boolean(u))
		.map(accountOf);
	return {
		id: p.id,
		name: p.name,
		notes: p.notes,
		created_at: d.now - 50 * DAY,
		accounts,
		plays: accounts.reduce((n, a) => n + a.plays, 0),
		watched_ms: accounts.reduce((n, a) => n + a.watched_ms, 0),
		last_activity_at: accounts.reduce<number | null>((m, a) => (Math.max(m ?? 0, a.last_activity_at ?? 0) || null), null)
	};
}

function libItem(d: DemoData, it: DemoItem): Item {
	const server = d.servers[it.server_id - 1]!;
	return {
		id: Math.abs(hash(it.id)),
		server_id: it.server_id,
		server_name: server.name,
		remote_id: it.id,
		library_id: it.library === 'Movies' ? 'lib-movies' : 'lib-shows',
		library_name: it.library,
		type: it.type,
		title: it.title,
		parent_title: it.series_title,
		season_number: it.season,
		episode_number: it.episode,
		year: it.year,
		added_at: it.added_at,
		runtime_ms: it.duration_ms,
		container: 'mkv',
		video_codec: it.codec,
		resolution: it.resolution,
		hdr: it.hdr,
		audio_codecs: ['eac3'],
		bitrate: 8_000_000,
		size_bytes: it.size_bytes,
		imdb_id: '',
		tmdb_id: '',
		tvdb_id: '',
		first_seen_at: it.added_at,
		last_seen_at: d.now - 3 * HOUR,
		removed_at: null
	};
}

function libraries(d: DemoData): Library[] {
	const out: Library[] = [];
	let id = 1;
	for (const s of d.servers) {
		for (const name of ['Movies', 'TV Shows']) {
			const n = d.items.filter((i) => i.server_id === s.id && i.library === name).length;
			out.push({
				id: id++,
				server_id: s.id,
				server_name: s.name,
				remote_id: name === 'Movies' ? 'lib-movies' : 'lib-shows',
				name,
				kind: name === 'Movies' ? 'movies' : 'tvshows',
				item_count: n * 38,
				updated_at: d.now - 6 * HOUR
			});
		}
	}
	return out;
}

function buckets(items: DemoItem[], f: (i: DemoItem) => string) {
	const m = new Map<string, { label: string; items: number; size_bytes: number }>();
	for (const it of items) {
		const k = f(it) || 'Unknown';
		const b = m.get(k) ?? { label: k, items: 0, size_bytes: 0 };
		b.items += 38;
		b.size_bytes += it.size_bytes * 38;
		m.set(k, b);
	}
	return [...m.values()].sort((a, b) => b.items - a.items);
}

function libraryOverview(d: DemoData, serverId: number) {
	const items = d.items.filter((i) => !serverId || i.server_id === serverId);
	const types = ['movie', 'episode'].map((type) => {
		const xs = items.filter((i) => i.type === type);
		return {
			type,
			items: xs.length * 38,
			items_with_size: xs.length * 38,
			size_bytes: xs.reduce((n, i) => n + i.size_bytes, 0) * 38,
			runtime_ms: xs.reduce((n, i) => n + i.duration_ms, 0) * 38
		};
	});
	const libs = libraries(d).filter((l) => !serverId || l.server_id === serverId);
	return {
		types,
		series: new Set(items.filter((i) => i.series_title).map((i) => `${i.server_id}:${i.series_title}`)).size * 6,
		libraries: libs.map((l) => {
			const xs = items.filter((i) => i.server_id === l.server_id && i.library === l.name);
			return {
				server_id: l.server_id,
				server_name: l.server_name,
				library_id: l.remote_id,
				library_name: l.name,
				items: xs.length * 38,
				items_with_size: xs.length * 38,
				size_bytes: xs.reduce((n, i) => n + i.size_bytes, 0) * 38
			};
		}),
		items: types.reduce((n, t) => n + t.items, 0),
		items_with_size: types.reduce((n, t) => n + t.items_with_size, 0),
		size_bytes: types.reduce((n, t) => n + t.size_bytes, 0),
		resolution: buckets(items, (i) => i.resolution),
		video_codec: buckets(items, (i) => i.codec),
		hdr: buckets(items, (i) => i.hdr || 'SDR'),
		container: buckets(items, () => 'mkv'),
		audio_codec: buckets(items, () => 'eac3'),
		growth: Array.from({ length: 12 }, (_, i) => ({
			month: new Date(d.now - (11 - i) * 30 * DAY).toISOString().slice(0, 7),
			items: 1500 + i * 85,
			added: 70 + ((i * 13) % 40)
		})),
		counts: Array.from({ length: 30 }, (_, i) => ({
			day: new Date(d.now - (29 - i) * DAY).toISOString().slice(0, 10),
			items: 2400 + i * 4
		})),
		recently_added: [...items].sort((a, b) => b.added_at - a.added_at).slice(0, 12).map((i) => libItem(d, i))
	};
}

type Handler = (d: DemoData, m: RegExpMatchArray, q: Query, now: number) => DemoResponse;

const range = (q: Query, now: number): [number, number] => [num(q.from, now - 30 * DAY), num(q.to, now)];

const GET: [RegExp, Handler][] = [
	[/^\/api\/v1\/setup\/status$/, () => ok({ setup_required: false, version: DEMO_VERSION })],
	[/^\/api\/v1\/health$/, () => ok({ status: 'ok', version: DEMO_VERSION })],
	[/^\/api\/v1\/auth\/me$/, () => ok({ account: ADMIN, csrf_token: 'demo' })],
	[/^\/api\/v1\/auth\/permissions$/, () => ok({ permissions: [] })],
	[/^\/api\/v1\/auth\/tokens$/, () => ok({ tokens: [] })],
	[
		/^\/api\/v1\/accounts$/,
		(d) =>
			ok({
				accounts: [
					{ id: 1, username: ADMIN.username, role: 'admin', role_id: 1, server_scope: null, totp_enabled: false, disabled: false, created_at: d.now - 90 * DAY, last_login_at: d.now }
				]
			})
	],
	[/^\/api\/v1\/roles$/, () => ok({ roles: [{ id: 1, name: 'admin', description: 'Full access.', builtin: true, permissions: ['*'], accounts: 1 }] })],
	[/^\/api\/v1\/dashboard$/, () => ok({ layout: null, source: 'builtin', updated_at: null, has_default: false })],
	[/^\/api\/v1\/servers$/, (d) => ok({ servers: d.servers })],
	[
		/^\/api\/v1\/servers\/(\d+)\/checks$/,
		(_d, m, q) => {
			const hours = num(q.hours, 24);
			const checks = hours * 60;
			return ok({
				server_id: Number(m[1]),
				hours,
				checks,
				successful: checks - 2,
				uptime_pct: 99.86,
				avg_latency_ms: 38 + Number(m[1]) * 7,
				definition: 'Sample data.'
			});
		}
	],
	[
		/^\/api\/v1\/servers\/(\d+)\/tasks$/,
		(d) => {
			const at = (ago: number) => new Date(d.now - ago).toISOString();
			const task = (id: string, name: string, category: string, description: string, schedule: string, ago: number, took: number) => ({
				id, name, category, description, schedule, state: 'idle', last_status: 'completed', last_started: at(ago + took), last_ended: at(ago)
			});
			return ok({
				read_at: at(0),
				tasks: [
					{ ...task('scan', 'Scan libraries', 'Library', 'Looks for new, changed and removed files.', 'Every 12 hours', 12 * HOUR, 4 * 60_000), state: 'running', progress: 62 },
					task('chapters', 'Extract chapter images', 'Library', 'Creates thumbnails for videos with chapters.', 'Every day at 02:00', 9 * HOUR, 38 * 60_000),
					{ ...task('subtitles', 'Download missing subtitles', 'Library', 'Searches for subtitles in the chosen languages.', 'Every day at 04:00', 7 * HOUR, 41_000), last_status: 'failed', last_error: 'The subtitle service did not answer in time.' },
					task('backup', 'Back up the database', 'Maintenance', 'Keeps a copy of the server database.', 'Every 3 days', 2 * DAY, 95_000),
					task('cache', 'Clean the cache', 'Maintenance', 'Deletes cached files nobody needs any more.', 'Every day at 03:00', 8 * HOUR, 12_000),
					task('logs', 'Delete old log files', 'Maintenance', 'Removes logs older than 30 days.', 'Every Sunday at 03:30, at startup', 3 * DAY, 2_000)
				]
			});
		}
	],
	[
		/^\/api\/v1\/servers\/(\d+)\/devices$/,
		(d, m) => {
			const users = d.users.filter((u) => u.server_id === Number(m[1]));
			const kinds = [['Living Room TV', 'Android TV', '4.8.1'], ['Pixel 9', 'Android', '3.4.62'], ['Chrome', 'Web', '4.9.0'], ['Apple TV', 'tvOS', '1.8.4']];
			const devices = users.slice(0, 40).map((u, i) => {
				const [name, client, app_version] = kinds[i % kinds.length];
				return { id: String(i), name, client, app_version, last_user_name: u.name, media_user_id: u.id, last_activity: new Date(d.now - i * i * HOUR).toISOString() };
			});
			return ok({ read_at: new Date(d.now).toISOString(), total: devices.length, devices });
		}
	],
	[
		/^\/api\/v1\/servers\/(\d+)\/activity-log$/,
		(d, m) => {
			const users = d.users.filter((u) => u.server_id === Number(m[1])).slice(0, 4);
			const who = (i: number) => users[i % users.length];
			const rows: [string, (name: string) => string, string, number | null][] = [
				['info', (n) => `${n} is playing The Quiet Harbor on Living Room TV`, '', 0],
				['info', () => 'Library scan finished', '14 items added, 2 removed', null],
				['warning', (n) => `Failed sign-in attempt for ${n}`, 'Wrong password', 1],
				['info', (n) => `${n} is online from Chrome`, '', 1],
				['error', () => 'Download missing subtitles failed', 'The subtitle service did not answer in time.', null],
				['info', (n) => `${n} has finished playing Night Shift Orchard - Cold Open on Apple TV`, '', 2],
				['info', () => 'The server started', '', null]
			];
			return ok({
				read_at: new Date(d.now).toISOString(),
				next_cursor: '',
				entries: rows.map(([severity, title, detail, u], i) => ({
					id: String(rows.length - i),
					time: new Date(d.now - (i * 47 + 6) * 60_000).toISOString(),
					severity,
					title: title(u === null ? '' : who(u).name),
					detail,
					media_user_id: u === null ? null : who(u).id,
					user_name: u === null ? '' : who(u).name,
					address: ''
				}))
			});
		}
	],
	[
		/^\/api\/v1\/sessions$/,
		(d, _m, _q, now) => {
			const sessions = liveSessions(d, now);
			return ok({
				servers: d.servers.map((s) => ({
					server_id: s.id,
					server_name: s.name,
					provider: s.provider,
					status: 'online',
					observed_at: new Date(now).toISOString(),
					realtime: true,
					sessions: sessions.filter((x) => x.server_id === s.id)
				})),
				generated_at: new Date(now).toISOString()
			});
		}
	],
	[
		/^\/api\/v1\/history$/,
		(d, _m, q) => {
			let rows = filterHistory(d, q);
			const sort = str(q.sort);
			if (sort === 'started_asc') rows = [...rows].reverse();
			else if (sort === 'watched_desc') rows = [...rows].sort((a, b) => b.watched_ms - a.watched_ms);
			else if (sort === 'watched_asc') rows = [...rows].sort((a, b) => a.watched_ms - b.watched_ms);
			const limit = Math.min(200, Math.max(1, num(q.limit, 50)));
			const offset = Math.max(0, num(q.offset, 0));
			return ok({ total: rows.length, limit, offset, items: rows.slice(offset, offset + limit) });
		}
	],
	[
		/^\/api\/v1\/history\/(\d+)$/,
		(d, m) => {
			const play = d.history.find((r) => r.id === Number(m[1]));
			if (!play) return err(404, 'not_found', 'No such play.');
			const mid = play.started_at + 20 * 60_000;
			const events = [
				{ ts: play.started_at, kind: 'start', position_ms: 0, details: null },
				...(play.paused_ms
					? [
							{ ts: mid, kind: 'pause', position_ms: 20 * 60_000, details: null },
							{ ts: mid + play.paused_ms, kind: 'resume', position_ms: 20 * 60_000, details: null }
						]
					: []),
				{ ts: play.stopped_at ?? play.started_at, kind: 'stop', position_ms: play.watched_ms, details: null }
			];
			return ok({ play, events });
		}
	],
	[
		/^\/api\/v1\/stats\/summary$/,
		(d, _m, q, now) => {
			const [from, to] = range(q, now);
			return ok(summarise(filterHistory(d, { ...q, from, to }), from, to));
		}
	],
	[
		/^\/api\/v1\/stats\/timeseries$/,
		(d, _m, q, now) => {
			const [from, to] = range(q, now);
			return ok(timeseries(filterHistory(d, { ...q, from, to }), bucketOf(q.bucket), from, to));
		}
	],
	[
		/^\/api\/v1\/stats\/concurrency$/,
		(d, _m, q, now) => {
			const [from, to] = range(q, now);
			return ok(concurrency(filterHistory(d, { ...q, from, to }), bucketOf(q.bucket), from, to));
		}
	],
	[
		/^\/api\/v1\/stats\/breakdown$/,
		(d, _m, q, now) => {
			const [from, to] = range(q, now);
			const dim = (str(q.dimension) || 'user') as Dimension;
			return ok({ dimension: dim, items: breakdown(filterHistory(d, { ...q, from, to }), dim, dim === 'day_hour' ? 168 : num(q.limit, 10)) });
		}
	],
	[
		/^\/api\/v1\/stats\/top$/,
		(d, _m, q, now) => {
			const [from, to] = range(q, now);
			return ok({ items: top(filterHistory(d, { ...q, from, to }), str(q.kind), str(q.sort), num(q.limit, 10)) });
		}
	],
	[
		/^\/api\/v1\/users$/,
		(d, _m, q) => {
			const needle = str(q.q).toLowerCase();
			const server = num(q.server_id, 0);
			const unlinkedOnly = str(q.linked) === '0';
			const xs = peopleUsers(d)
				.filter(
					(u) =>
						(!server || u.server_id === server) &&
						(!needle || u.name.toLowerCase().includes(needle)) &&
						(!unlinkedOnly || u.person_id === null)
				);
			const limit = num(q.limit, 50);
			const offset = num(q.offset, 0);
			return ok({ total: xs.length, items: sortUsers(xs, q.sort).slice(offset, offset + limit) });
		}
	],
	[
		/^\/api\/v1\/users\/(\d+)$/,
		(d, m) => {
			const u = peopleUsers(d).find((x) => x.id === Number(m[1]));
			if (!u) return err(404, 'not_found', 'No such user.');
			return ok({
				user: u,
				...userDetail(d, u),
				person: u.person_id ? personOf(d, u.person_id) : null,
				management: { available: false, reason: 'This is a demo.' },
				emails: [],
				whmcs_link: ''
			});
		}
	],
	[/^\/api\/v1\/users\/shared-addresses$/, (d, _m, q) => ok(sharedAddresses(d, q))],
	[/^\/api\/v1\/users\/(\d+)\/shared-addresses$/, (d, m) => ok(neighboursOf(d, [Number(m[1])]))],
	[
		/^\/api\/v1\/people\/(\d+)\/shared-addresses$/,
		(d, m) => ok(neighboursOf(d, d.people.find((p) => p.id === Number(m[1]))?.user_ids ?? []))
	],
	[/^\/api\/v1\/users\/(\d+)\/addresses$/, (d, m) => ok(addressesOf(d, [Number(m[1])]))],
	[
		/^\/api\/v1\/people\/(\d+)\/addresses$/,
		(d, m) => ok(addressesOf(d, d.people.find((p) => p.id === Number(m[1]))?.user_ids ?? []))
	],
	[/^\/api\/v1\/history\/settings$/, () => ok({ min_watch_seconds: 30 })],
	[
		/^\/api\/v1\/people$/,
		(d, _m, q) => {
			const needle = str(q.q).toLowerCase();
			const xs = d.people
				.map((p) => personOf(d, p.id)!)
				.filter((p) => [p, ...p.accounts].some((x) => x.name.toLowerCase().includes(needle)));
			const offset = num(q.offset, 0);
			return ok({ total: xs.length, items: xs.slice(offset, offset + num(q.limit, 500)) });
		}
	],
	[
		/^\/api\/v1\/people\/directory$/,
		(d, _m, q) => {
			const needle = str(q.q).toLowerCase();
			const server = num(q.server_id, 0);
			const entries = [
				...d.people.map((p) => personOf(d, p.id)!).map((p) => ({
					kind: 'person' as const,
					person_id: p.id as number | null,
					name: p.name,
					accounts: p.accounts.filter((a) => !server || a.server_id === server),
					plays: p.plays,
					watched_ms: p.watched_ms,
					last_activity_at: p.last_activity_at
				})),
				...peopleUsers(d)
					.filter((u) => u.person_id === null)
					.map((u) => ({
						kind: 'account' as const,
						person_id: null as number | null,
						name: u.name,
						accounts: [accountOf(u)],
						plays: u.plays,
						watched_ms: u.watched_ms,
						last_activity_at: u.last_activity_at
					}))
			].filter((e) => e.accounts.length > 0 && (!needle || e.name.toLowerCase().includes(needle)));
			const limit = num(q.limit, 50);
			const offset = num(q.offset, 0);
			return ok({ total: entries.length, items: sortUsers(entries, q.sort).slice(offset, offset + limit) });
		}
	],
	[/^\/api\/v1\/people\/suggestions$/, () => ok({ items: [], limit: 50 })],
	[/^\/api\/v1\/people\/settings$/, () => ok({ auto_link: true, server_emails: false })],
	[/^\/api\/v1\/whmcs\/settings$/, () => ok({ admin_url: '' })],
	[/^\/api\/v1\/badges$/, () => ok({ rev: '', items: [] })],
	[/^\/api\/v1\/badges\/settings$/, () => ok({ url: '', loaded_at: null, skipped: 0, items: [] })],
	[
		/^\/api\/v1\/people\/(\d+)\/profile$/,
		(d, m) => {
			const person = personOf(d, Number(m[1]));
			if (!person) return err(404, 'not_found', 'No such person.');
			const uids = new Set(person.accounts.map((a) => a.id));
			const rows = d.history.filter((r) => r.media_user_id !== null && uids.has(r.media_user_id));
			const count = (f: (r: HistoryRow) => string) => {
				const mm = new Map<string, { label: string; plays: number; watched_ms: number }>();
				for (const r of rows) {
					const e = mm.get(f(r)) ?? { label: f(r), plays: 0, watched_ms: 0 };
					e.plays++;
					e.watched_ms += r.watched_ms;
					mm.set(f(r), e);
				}
				return [...mm.values()].sort((a, b) => b.plays - a.plays);
			};
			const devs = new Map<string, { name: string; client: string; plays: number; watched_ms: number; last_at: number }>();
			for (const r of rows) {
				const e = devs.get(r.device_name) ?? { name: r.device_name, client: r.client, plays: 0, watched_ms: 0, last_at: 0 };
				e.plays++;
				e.watched_ms += r.watched_ms;
				e.last_at = Math.max(e.last_at, r.started_at);
				devs.set(r.device_name, e);
			}
			return ok({
				profile: {
					person,
					totals: {
						plays: rows.length,
						watched_ms: rows.reduce((n, r) => n + r.watched_ms, 0),
						completed: rows.filter((r) => r.outcome === 'completed').length,
						transcode_pct: rows.length
							? Math.round((rows.filter((r) => r.play_method === 'transcode').length / rows.length) * 1000) / 10
							: null,
						first_play_at: rows.length ? rows[rows.length - 1]!.started_at : null,
						last_play_at: rows.length ? rows[0]!.started_at : null
					},
					servers: [...new Set(person.accounts.map((a) => a.server_id))].map((sid) => {
						const accs = person.accounts.filter((a) => a.server_id === sid);
						return {
							server_id: sid,
							server_name: accs[0]!.server_name,
							provider: accs[0]!.provider,
							accounts: accs.length,
							plays: accs.reduce((n, a) => n + a.plays, 0),
							watched_ms: accs.reduce((n, a) => n + a.watched_ms, 0),
							last_activity_at: accs[0]!.last_activity_at
						};
					}),
					devices: [...devs.values()].sort((a, b) => b.plays - a.plays),
					clients: count((r) => r.client),
					types: count((r) => r.item_type),
					genres: [],
					genre_plays: 0
				},
				recent: rows.slice(0, 10),
				emails: [],
				whmcs_link: ''
			});
		}
	],
	[/^\/api\/v1\/labels$/, () => ok({ items: LABELS.map(({ ids, ...l }) => ({ ...l, members: ids.length })) })],
	[
		/^\/api\/v1\/libraries$/,
		(d, _m, q) => ok({ items: libraries(d).filter((l) => !num(q.server_id, 0) || l.server_id === num(q.server_id, 0)) })
	],
	[
		/^\/api\/v1\/library\/status$/,
		(d, _m, q, now) => {
			const server = num(q.server_id, 0);
			const libs = libraries(d);
			return ok({
				interval_ms: 6 * HOUR,
				servers: d.servers
					.filter((s) => !server || s.id === server)
					.map((s) => {
						const mine = libs.filter((l) => l.server_id === s.id);
						const total = mine.reduce((n, l) => n + (l.item_count ?? 0), 0);
						return {
							server_id: s.id,
							server_name: s.name,
							provider: s.provider,
							supported: true,
							sync: {
								server_id: s.id,
								enabled: true,
								generation: 4,
								running: false,
								pass_started_at: now - 6 * HOUR - 90_000,
								last_complete_at: now - 6 * HOUR,
								last_attempt_at: now - 6 * HOUR,
								complete_passes: 4,
								baseline_at: now - 30 * DAY,
								items_seen: total,
								items_total: total,
								last_error: '',
								last_added: 12,
								last_removed: 1,
								last_incremental_at: now - 10 * 60_000,
								incremental: true
							},
							syncing: false,
							libraries: mine.map((l) => ({ id: l.remote_id, name: l.name, done: true, items_seen: l.item_count ?? 0, items_total: l.item_count })),
							items: total,
							items_with_size: total,
							complete: true
						};
					})
			});
		}
	],
	[
		/^\/api\/v1\/library\/items$/,
		(d, _m, q) => {
			const type = str(q.type);
			const want = str(q.q).toLowerCase();
			let items = d.items.map((it) => libItem(d, it));
			if (type === 'series') {
				const shows = new Map(items.filter((i) => i.parent_title).map((i) => [`${i.server_id}:${i.parent_title}`, i]));
				items = [...shows.values()].map((i) => ({ ...i, type: 'series', title: i.parent_title, parent_title: '', season_number: null, episode_number: null }));
			}
			items = items.filter(
				(i) =>
					(!num(q.server_id, 0) || i.server_id === num(q.server_id, 0)) &&
					(!type || i.type === type) &&
					`${i.title}\n${i.parent_title}`.toLowerCase().includes(want) &&
					q.removed !== 'true'
			);
			const sort = parseSort(str(q.sort), 'added_desc');
			const by = { title: 'title', size: 'size_bytes', runtime: 'runtime_ms' }[sort.key as string] ?? 'added_at';
			const rows = sortRows(items, (i) => i[by as 'title'], sort.dir);
			return ok({ total: rows.length, items: rows.slice(num(q.offset, 0), num(q.offset, 0) + num(q.limit, 50)) });
		}
	],
	[/^\/api\/v1\/library\/overview$/, (d, _m, q) => ok(libraryOverview(d, num(q.server_id, 0)))],
	[
		/^\/api\/v1\/devices$/,
		(d, _m, q) => {
			const server = num(q.server_id, 0);
			const map = new Map<string, { row: HistoryRow; plays: number; first: number; last: number }>();
			for (const r of d.history) {
				if (server && r.server_id !== server) continue;
				const k = `${r.server_id}:${r.device_name}`;
				const e = map.get(k) ?? { row: r, plays: 0, first: r.started_at, last: r.started_at };
				e.plays++;
				e.first = Math.min(e.first, r.started_at);
				e.last = Math.max(e.last, r.started_at);
				map.set(k, e);
			}
			let id = 1;
			return ok({
				items: [...map.values()].map((e) => ({
					id: id++,
					server_id: e.row.server_id,
					server_name: e.row.server_name,
					remote_id: `dev-${Math.abs(hash(e.row.device_name))}`,
					name: e.row.device_name,
					client: e.row.client,
					app_version: '',
					last_user_id: e.row.media_user_id,
					last_user_name: e.row.user_name,
					first_seen_at: e.first,
					last_seen_at: e.last,
					plays: e.plays
				}))
			});
		}
	],
	[
		/^\/api\/v1\/uptime$/,
		(d, _m, q, now) => {
			const days = num(q.days, 30);
			const span = (n: number, pct: number) => ({
				up_ms: n * DAY * (pct / 100),
				down_ms: n * DAY * (1 - pct / 100),
				maintenance_ms: 0,
				no_data_ms: 0,
				checks: n * 1440,
				failed: Math.round(n * 1440 * (1 - pct / 100)),
				uptime_pct: pct
			});
			return ok({
				days,
				observed_from: 'Waywatch host',
				definition: 'Share of check time the server was reachable (sample data).',
				servers: d.servers.map((s, i) => ({
					server_id: s.id,
					name: s.name,
					enabled: true,
					status: 'online',
					uptime: {
						server_id: s.id,
						windows: {
							'24h': span(1, 100),
							'7d': span(7, 99.95 - i * 0.02),
							'30d': span(30, 99.9 - i * 0.04),
							'90d': span(90, 99.8 - i * 0.05)
						},
						days: Array.from({ length: days }, (_, k) => {
							const pct = (k * 7 + i * 3) % 29 === 0 ? 96.5 : 100;
							return {
								day: new Date(now - (days - 1 - k) * DAY).toISOString().slice(0, 10),
								uptime_pct: pct,
								up_ms: DAY * (pct / 100),
								down_ms: DAY * (1 - pct / 100),
								maintenance_ms: 0,
								checks: 1440
							};
						})
					},
					open_incident: null
				}))
			});
		}
	],
	[/^\/api\/v1\/incidents$/, () => ok({ incidents: [] })],
	[/^\/api\/v1\/maintenance$/, () => ok({ windows: [] })],
	[/^\/api\/v1\/agents$/, () => ok({ agents: [] })],
	[/^\/api\/v1\/agents\/enrollments$/, () => ok({ enrollments: [] })],
	[
		/^\/api\/v1\/diagnostics\/overview$/,
		(d, _m, q, now) => {
			const from = num(q.from, now - 7 * DAY);
			const to = num(q.to, now);
			const rows = filterHistory(d, { ...q, from, to });
			return ok({
				from,
				to,
				summary: {
					plays: rows.length,
					converted: rows.filter((r) => r.play_method === 'transcode').length,
					with_suspected_stalls: 0,
					slow_transcodes: 0,
					interrupted_by_server: 0,
					with_transcoder_samples: 0,
					truncated: false
				},
				findings: [],
				flagged_plays: [],
				availability: d.servers.map((s) => ({ server_id: s.id, server_name: s.name, checks: 10_080, failed: 3, incidents: 0, interrupted_plays: 0 })),
				observed_from: 'Waywatch host'
			});
		}
	],
	[
		/^\/api\/v1\/notifications\/inbox$/,
		(d) => {
			const items = [
				{ id: 3, ts: d.now - 35 * 60_000, trigger: 'stream.transcode', server_id: 2, severity: 'info', title: 'quill started a transcode on Harbor (Jellyfin)', body: 'Glass Meridian is being converted to 1080p H.264 (subtitle burn-in).', test: false, read: false },
				{ id: 2, ts: d.now - 6 * HOUR, trigger: 'server_restored', server_id: 1, severity: 'success', title: 'Atlas (Plex) is back online', body: 'Down for 3 minutes.', test: false, read: true },
				{ id: 1, ts: d.now - 6 * HOUR - 3 * 60_000, trigger: 'server_offline', server_id: 1, severity: 'critical', title: 'Atlas (Plex) is unreachable', body: 'Three checks in a row failed.', test: false, read: true }
			];
			return ok({ notifications: items, unread: items.filter((i) => !i.read).length });
		}
	],
	[
		/^\/api\/v1\/notifications\/channels$/,
		(d) =>
			ok({
				channels: [
					{ id: 1, name: 'Discord #media', kind: 'discord', enabled: true, config: {}, has_secret: true, secret_fields: ['webhook_url'], quiet_hours: { enabled: false }, created_at: d.now - 40 * DAY, updated_at: d.now - 40 * DAY }
				]
			})
	],
	[
		/^\/api\/v1\/notifications\/rules$/,
		(d) =>
			ok({
				rules: [
					{ id: 1, name: 'Tell me when a server goes down', trigger: 'server_offline', enabled: true, server_ids: null, channel_ids: [1], conditions: {}, template: {}, cooldown_seconds: 300, bypass_quiet_hours: true, escalation: null, created_at: d.now - 40 * DAY, updated_at: d.now - 40 * DAY }
				]
			})
	],
	[/^\/api\/v1\/notifications\/triggers$/, () => ok({
				triggers: [
					{ id: 'server_offline', name: 'Server offline', description: 'Waywatch could not reach a server on two consecutive polls.', severity: 'critical', available: true, fields: [], conditions: [], default_cooldown_seconds: 300, supports_escalation: true, dedup_key: 'server' }
				],
				template_functions: []
			})],
	[/^\/api\/v1\/notifications\/channel-kinds$/, () => ok({ channel_kinds: [] })],
	[/^\/api\/v1\/notifications\/deliveries$/, () => ok({ deliveries: [] })],
	[/^\/api\/v1\/reports$/, () => ok({ reports: [] })],
	[/^\/api\/v1\/rules$/, () => ok({ rules: [] })],
	[/^\/api\/v1\/api-monitors\/account$/, () => ok({ available: false })],
	[/^\/api\/v1\/integrations$/, () => ok({ integrations: [] })],
	[/^\/api\/v1\/backups$/, () => ok({ items: [] })]
];

let cache: { key: number; data: DemoData } | null = null;

/** Fixture data for the day containing `now` (stable within a session). */
export function dataFor(now: number): DemoData {
	const key = Math.floor(now / DAY);
	if (!cache || cache.key !== key) cache = { key, data: buildData(now) };
	return cache.data;
}

/** Splits "/path?x=1" into the path and its query. */
function split(path: string): [string, Query] {
	const i = path.indexOf('?');
	if (i < 0) return [path, {}];
	const q: Query = {};
	for (const [k, v] of new URLSearchParams(path.slice(i + 1))) q[k] = v;
	return [path.slice(0, i), q];
}

export function handle(method: string, rawPath: string, query: Query = {}, now: number = Date.now()): DemoResponse {
	const [path, extra] = split(rawPath);
	const q = { ...extra, ...query };
	if (method !== 'GET' && method !== 'HEAD') {
		return err(403, 'demo_readonly', 'This is a demo: nothing is saved or changed.');
	}
	const d = dataFor(now);
	for (const [re, fn] of GET) {
		const m = path.match(re);
		if (m) return fn(d, m, q, now);
	}
	return err(404, 'not_found', 'No such API endpoint.');
}
