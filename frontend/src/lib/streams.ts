// What a live stream carries, in words, and how full a server is.

import { channelsLabel, codecLabel, formatBitrate, formatNumber, plural } from './format.ts';
import type { LiveSession, StreamInfo } from './types.ts';

/** "1080p · HEVC · HDR10 · 9.5 Mbps", without what is not known. */
export function streamLine(x: StreamInfo, res: string): string {
	return [res, codecLabel(x.video_codec), x.hdr && x.hdr !== 'SDR' ? x.hdr : '', formatBitrate(x.bitrate)]
		.filter((v) => v && v !== '—')
		.join(' · ');
}

export function audioLine(x: StreamInfo): string {
	return [codecLabel(x.audio_codec), channelsLabel(x.audio_channels)].filter(Boolean).join(' ');
}

/**
 * Whether the video is re-encoded: the server's decision when it gives one,
 * otherwise from the codecs and heights (as videoTranscoded in internal/notify).
 */
export function videoTranscoded(s: Pick<LiveSession, 'method' | 'source' | 'output' | 'transcode'>): boolean {
	if (s.transcode?.video_decision) return s.transcode.video_decision.toLowerCase() === 'transcode';
	if (s.method !== 'transcode' || !s.output) return false;
	const [src, out] = [s.source ?? {}, s.output];
	if (src.video_codec && out.video_codec && src.video_codec.toLowerCase() !== out.video_codec.toLowerCase()) return true;
	return !!src.height && !!out.height && src.height !== out.height;
}

export type SlotLevel = 'ok' | 'near' | 'full';

/** How close `used` is to `max` (0 = no limit): the last free slot, or 90% of a large limit, is near. */
export function slotLevel(used: number, max: number): SlotLevel {
	if (!max || !used) return 'ok';
	if (used >= max) return 'full';
	return max - used === 1 || used / max >= 0.9 ? 'near' : 'ok';
}

/** "1 stream slot left on Silo", or '' while there is room. */
export function slotNote(server: string, what: 'stream' | 'video transcode', used: number, max: number): string {
	const level = slotLevel(used, max);
	if (level === 'ok') return '';
	if (level === 'near') return `${plural(max - used, `${what} slot`)} left on ${server}`;
	return used > max
		? `${server} is over its limit of ${plural(max, what)} (${formatNumber(used)} running)`
		: `${server} is at its limit of ${plural(max, what)}`;
}
