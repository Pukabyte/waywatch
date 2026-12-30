// Formatting helpers. Pure functions, unit-tested in format.test.ts.

import type { PlayMethod, ProviderKind, Timestamp } from './types.ts';

/** Reads a Unix-ms number or an RFC 3339 string; null when absent/invalid. */
export function toMs(t: Timestamp | null | undefined): number | null {
	if (t === null || t === undefined || t === '') return null;
	if (typeof t === 'number') return Number.isFinite(t) && t > 0 ? t : null;
	const ms = Date.parse(t);
	// Go's zero time (0001-01-01) means "unset".
	return Number.isFinite(ms) && ms > 0 ? ms : null;
}

/** Human duration: "45s", "12m", "1h 05m", "3d 4h". */
export function formatDuration(ms: number | null | undefined): string {
	if (ms === null || ms === undefined || !Number.isFinite(ms) || ms < 0) return '—';
	const s = Math.floor(ms / 1000);
	if (s < 60) return `${s}s`;
	const m = Math.floor(s / 60);
	if (m < 60) return `${m}m`;
	const h = Math.floor(m / 60);
	if (h < 24) return `${h}h ${String(m % 60).padStart(2, '0')}m`;
	const d = Math.floor(h / 24);
	return `${d}d ${h % 24}h`;
}

/** Long-form total for large aggregates: "1,234 h" style when ≥ 100 hours. */
export function formatHours(ms: number | null | undefined): string {
	if (ms === null || ms === undefined || !Number.isFinite(ms) || ms < 0) return '—';
	const h = ms / 3_600_000;
	if (h < 1) return formatDuration(ms);
	if (h < 100) return `${h.toFixed(1)} h`;
	return `${Math.round(h).toLocaleString('en-US')} h`;
}

/** Playback clock: "4:05", "1:02:09". */
export function formatClock(ms: number | null | undefined): string {
	if (ms === null || ms === undefined || !Number.isFinite(ms) || ms < 0) return '--:--';
	const total = Math.floor(ms / 1000);
	const h = Math.floor(total / 3600);
	const m = Math.floor((total % 3600) / 60);
	const s = total % 60;
	const ss = String(s).padStart(2, '0');
	return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`;
}

const BYTE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];

/** Decimal (SI) bytes: "1.5 GB". */
export function formatBytes(bytes: number | null | undefined): string {
	if (bytes === null || bytes === undefined || !Number.isFinite(bytes) || bytes < 0) return '—';
	if (bytes < 1000) return `${Math.round(bytes)} B`;
	let v = bytes;
	let i = 0;
	while (v >= 1000 && i < BYTE_UNITS.length - 1) {
		v /= 1000;
		i++;
	}
	return `${v >= 100 ? Math.round(v) : v.toFixed(1)} ${BYTE_UNITS[i]}`;
}

/** Bits per second: "8.2 Mbps", "320 kbps". */
export function formatBitrate(bps: number | null | undefined): string {
	if (bps === null || bps === undefined || !Number.isFinite(bps) || bps <= 0) return '—';
	if (bps >= 1e9) return `${(bps / 1e9).toFixed(1)} Gbps`;
	if (bps >= 1e6) return `${(bps / 1e6).toFixed(bps >= 1e8 ? 0 : 1)} Mbps`;
	if (bps >= 1e3) return `${Math.round(bps / 1e3)} kbps`;
	return `${Math.round(bps)} bps`;
}

/** "just now", "5 min ago", "3 h ago", "2 d ago", or a date when older. */
export function relativeTime(t: Timestamp | null | undefined, now: number = Date.now()): string {
	const ms = toMs(t);
	if (ms === null) return 'never';
	const diff = now - ms;
	const future = diff < 0;
	const a = Math.abs(diff) / 1000;
	let out: string;
	if (a < 45) return future ? 'in a moment' : 'just now';
	else if (a < 3600) out = `${Math.round(a / 60)} min`;
	else if (a < 86400) out = `${Math.round(a / 3600)} h`;
	else if (a < 86400 * 30) out = `${Math.round(a / 86400)} d`;
	else return formatDate(ms);
	return future ? `in ${out}` : `${out} ago`;
}

/** Locale date: "14 Dec 2026". */
export function formatDate(t: Timestamp | null | undefined): string {
	const ms = toMs(t);
	if (ms === null) return '—';
	return new Date(ms).toLocaleDateString(undefined, {
		day: 'numeric',
		month: 'short',
		year: 'numeric'
	});
}

/** Locale date and time: "14 Dec 2026, 21:04". */
export function formatDateTime(t: Timestamp | null | undefined): string {
	const ms = toMs(t);
	if (ms === null) return '—';
	return new Date(ms).toLocaleString(undefined, {
		day: 'numeric',
		month: 'short',
		year: 'numeric',
		hour: '2-digit',
		minute: '2-digit'
	});
}

/** Locale time: "21:04:09" (seconds optional). */
export function formatTime(t: Timestamp | null | undefined, seconds = false): string {
	const ms = toMs(t);
	if (ms === null) return '—';
	return new Date(ms).toLocaleTimeString(undefined, {
		hour: '2-digit',
		minute: '2-digit',
		...(seconds ? { second: '2-digit' } : {})
	});
}

/** Resolution label by frame size, matching the backend's history labels. */
export function resolutionLabel(width?: number | null, height?: number | null): string {
	const w = width ?? 0;
	const h = height ?? 0;
	if (h <= 0 && w <= 0) return '';
	if (w >= 3800 || h >= 2000) return '4K';
	if (w >= 1900 || h >= 1000) return '1080p';
	if (w >= 1260 || h >= 700) return '720p';
	if (h >= 560) return '576p';
	if (h >= 470) return '480p';
	return 'SD';
}

/** Integer with thousands separators. */
export function formatNumber(n: number | null | undefined): string {
	if (n === null || n === undefined || !Number.isFinite(n)) return '—';
	return Math.round(n).toLocaleString('en-US');
}

/** Compact counts: 950, 1.2k, 34k, 1.1M. */
export function formatCompact(n: number | null | undefined): string {
	if (n === null || n === undefined || !Number.isFinite(n)) return '—';
	const a = Math.abs(n);
	if (a < 1000) return String(Math.round(n));
	if (a < 1e6) return `${(n / 1e3).toFixed(a < 1e4 ? 1 : 0)}k`;
	return `${(n / 1e6).toFixed(a < 1e7 ? 1 : 0)}M`;
}

/** Percentage of part in total, or of a ready percent value. */
export function formatPercent(value: number | null | undefined, digits = 0): string {
	if (value === null || value === undefined || !Number.isFinite(value)) return '—';
	return `${value.toFixed(digits)}%`;
}

export function percentOf(part: number, total: number): number | null {
	if (!total) return null;
	return (part / total) * 100;
}

/** "S01E02" (either number may be missing). */
export function episodeCode(season?: number | null, episode?: number | null): string {
	const s = season ?? null;
	const e = episode ?? null;
	if (s === null && e === null) return '';
	const p = (n: number) => String(n).padStart(2, '0');
	return `${s !== null ? 'S' + p(s) : ''}${e !== null ? 'E' + p(e) : ''}`;
}

/** Primary/secondary display title for an item. */
export function itemTitles(item: {
	type?: string;
	item_type?: string;
	title: string;
	series_title?: string | null;
	season_number?: number | null;
	episode_number?: number | null;
	year?: number | null;
}): { primary: string; secondary: string } {
	const type = item.type ?? item.item_type;
	if (item.series_title) {
		const code = episodeCode(item.season_number, item.episode_number);
		if (type === 'track' || type === 'audiobook') {
			return { primary: item.title, secondary: item.series_title };
		}
		return { primary: item.series_title, secondary: [code, item.title].filter(Boolean).join(' · ') };
	}
	return { primary: item.title || 'Untitled', secondary: item.year ? String(item.year) : '' };
}

export const METHOD_LABELS: Record<PlayMethod, string> = {
	direct_play: 'Direct play',
	direct_stream: 'Direct stream',
	transcode: 'Transcode',
	unknown: 'Unknown'
};

export function methodLabel(m: string | null | undefined): string {
	return METHOD_LABELS[(m ?? 'unknown') as PlayMethod] ?? humanize(m ?? 'unknown');
}

export const PROVIDER_LABELS: Record<ProviderKind, string> = {
	emby: 'Emby',
	jellyfin: 'Jellyfin',
	plex: 'Plex',
	silo: 'Silo'
};

/** Progress bar colour of each media server product. */
export const PROVIDER_COLORS: Record<ProviderKind, string> = { plex: '#e5a00d', emby: '#52b54b', jellyfin: '#00a4dc', silo: '#6ab0f5' };

export function providerLabel(p: string | null | undefined): string {
	return PROVIDER_LABELS[p as ProviderKind] ?? humanize(p ?? '');
}

/** snake_case / kebab / CamelCase codes to "Sentence case". */
export function humanize(code: string | null | undefined): string {
	if (!code) return '';
	const spaced = code
		.replace(/[_\-.]+/g, ' ')
		.replace(/([a-z0-9])([A-Z])/g, '$1 $2')
		.trim()
		.toLowerCase();
	return spaced.charAt(0).toUpperCase() + spaced.slice(1);
}

/** Codec labels as commonly written. */
export function codecLabel(c: string | null | undefined): string {
	if (!c) return '';
	const map: Record<string, string> = {
		h264: 'H.264',
		avc: 'H.264',
		hevc: 'HEVC',
		h265: 'HEVC',
		av1: 'AV1',
		vp9: 'VP9',
		mpeg2video: 'MPEG-2',
		aac: 'AAC',
		ac3: 'AC3',
		eac3: 'EAC3',
		dts: 'DTS',
		truehd: 'TrueHD',
		flac: 'FLAC',
		opus: 'Opus',
		mp3: 'MP3'
	};
	return map[c.toLowerCase()] ?? c.toUpperCase();
}

/** Audio channel count to "5.1" style. */
export function channelsLabel(n: number | null | undefined): string {
	if (!n) return '';
	if (n === 1) return 'Mono';
	if (n === 2) return 'Stereo';
	if (n === 6) return '5.1';
	if (n === 8) return '7.1';
	return `${n} ch`;
}

/** Remaining time and wall-clock finish for a playing item. */
export function eta(
	positionMs: number,
	durationMs: number | null | undefined,
	now: number = Date.now()
): { remainingMs: number; endsAt: number } | null {
	if (!durationMs || durationMs <= 0) return null;
	const remainingMs = Math.max(0, durationMs - positionMs);
	return { remainingMs, endsAt: now + remainingMs };
}

/** Clamp to 0..100 for progress bars. */
export function progressPct(positionMs: number, durationMs: number | null | undefined): number | null {
	if (!durationMs || durationMs <= 0) return null;
	return Math.min(100, Math.max(0, (positionMs / durationMs) * 100));
}

/** Plural helper: plural(1, 'play') -> "1 play", plural(3, 'play') -> "3 plays". */
export function plural(n: number, word: string, pluralWord = word + 's'): string {
	return `${formatNumber(n)} ${n === 1 ? word : pluralWord}`;
}

/** Tidies a client address for display: unwraps IPv4-mapped IPv6 (::ffff:1.2.3.4),
 * shortens long IPv6 to its first and last groups, and reports the family. */
export function displayAddress(addr: string): { text: string; full: string; family: 4 | 6 } {
	const m = /^::ffff:(\d{1,3}(?:\.\d{1,3}){3})$/i.exec(addr);
	if (m) return { text: m[1], full: m[1], family: 4 };
	if (!addr.includes(':')) return { text: addr, full: addr, family: 4 };
	const parts = addr.split(':');
	const text = addr.length > 22 && parts.length > 5 ? `${parts[0]}:${parts[1]}:\u2026:${parts[parts.length - 1]}` : addr;
	return { text, full: addr, family: 6 };
}
