import { describe, expect, it } from 'vitest';
import {
	channelsLabel,
	codecLabel,
	episodeCode,
	eta,
	formatBitrate,
	formatBytes,
	formatClock,
	formatCompact,
	formatDuration,
	formatHours,
	formatNumber,
	humanize,
	itemTitles,
	methodLabel,
	progressPct,
	relativeTime,
	resolutionLabel,
	toMs
} from './format.ts';

describe('toMs', () => {
	it('accepts unix ms and RFC 3339 strings', () => {
		expect(toMs(1_700_000_000_000)).toBe(1_700_000_000_000);
		expect(toMs('2026-12-14T10:00:00Z')).toBe(Date.UTC(2026, 11, 14, 10));
	});
	it('treats empty, invalid and Go zero time as null', () => {
		expect(toMs(null)).toBeNull();
		expect(toMs(undefined)).toBeNull();
		expect(toMs('')).toBeNull();
		expect(toMs('garbage')).toBeNull();
		expect(toMs('0001-01-01T00:00:00Z')).toBeNull();
		expect(toMs(0)).toBeNull();
	});
});

describe('durations', () => {
	it('formats human durations', () => {
		expect(formatDuration(0)).toBe('0s');
		expect(formatDuration(45_000)).toBe('45s');
		expect(formatDuration(12 * 60_000)).toBe('12m');
		expect(formatDuration(65 * 60_000)).toBe('1h 05m');
		expect(formatDuration((3 * 24 + 4) * 3_600_000)).toBe('3d 4h');
		expect(formatDuration(null)).toBe('—');
		expect(formatDuration(-5)).toBe('—');
	});
	it('formats playback clocks', () => {
		expect(formatClock(0)).toBe('0:00');
		expect(formatClock(245_000)).toBe('4:05');
		expect(formatClock(3_729_000)).toBe('1:02:09');
		expect(formatClock(undefined)).toBe('--:--');
	});
	it('formats hour totals', () => {
		expect(formatHours(30 * 60_000)).toBe('30m');
		expect(formatHours(5.25 * 3_600_000)).toBe('5.3 h');
		expect(formatHours(1234 * 3_600_000)).toBe('1,234 h');
	});
});

describe('bytes and bitrates', () => {
	it('formats decimal bytes', () => {
		expect(formatBytes(512)).toBe('512 B');
		expect(formatBytes(1500)).toBe('1.5 KB');
		expect(formatBytes(1_500_000_000)).toBe('1.5 GB');
		expect(formatBytes(250_000_000_000)).toBe('250 GB');
		expect(formatBytes(null)).toBe('—');
	});
	it('formats bitrates', () => {
		expect(formatBitrate(320_000)).toBe('320 kbps');
		expect(formatBitrate(8_200_000)).toBe('8.2 Mbps');
		expect(formatBitrate(120_000_000)).toBe('120 Mbps');
		expect(formatBitrate(1_500_000_000)).toBe('1.5 Gbps');
		expect(formatBitrate(0)).toBe('—');
	});
});

describe('relativeTime', () => {
	const now = Date.UTC(2026, 11, 14, 12);
	it('describes recent times', () => {
		expect(relativeTime(now - 10_000, now)).toBe('just now');
		expect(relativeTime(now - 5 * 60_000, now)).toBe('5 min ago');
		expect(relativeTime(now - 3 * 3_600_000, now)).toBe('3 h ago');
		expect(relativeTime(now - 2 * 86_400_000, now)).toBe('2 d ago');
		expect(relativeTime(now + 10 * 60_000, now)).toBe('in 10 min');
	});
	it('handles missing values', () => {
		expect(relativeTime(null, now)).toBe('never');
	});
});

describe('resolutionLabel', () => {
	it('matches backend labels', () => {
		expect(resolutionLabel(3840, 2160)).toBe('4K');
		expect(resolutionLabel(3840, 1600)).toBe('4K');
		expect(resolutionLabel(1920, 800)).toBe('1080p');
		expect(resolutionLabel(1280, 720)).toBe('720p');
		expect(resolutionLabel(720, 576)).toBe('576p');
		expect(resolutionLabel(720, 480)).toBe('480p');
		expect(resolutionLabel(320, 240)).toBe('SD');
		expect(resolutionLabel(0, 0)).toBe('');
		expect(resolutionLabel(undefined, undefined)).toBe('');
	});
});

describe('numbers', () => {
	it('formats counts', () => {
		expect(formatNumber(1234567)).toBe('1,234,567');
		expect(formatCompact(950)).toBe('950');
		expect(formatCompact(1234)).toBe('1.2k');
		expect(formatCompact(34_000)).toBe('34k');
		expect(formatCompact(1_100_000)).toBe('1.1M');
	});
});

describe('labels', () => {
	it('builds episode codes and titles', () => {
		expect(episodeCode(1, 2)).toBe('S01E02');
		expect(episodeCode(null, 7)).toBe('E07');
		expect(episodeCode(undefined, undefined)).toBe('');
		expect(
			itemTitles({
				type: 'episode',
				title: 'Pilot',
				series_title: 'Show',
				season_number: 1,
				episode_number: 1
			})
		).toEqual({ primary: 'Show', secondary: 'S01E01 · Pilot' });
		expect(itemTitles({ type: 'movie', title: 'Film', year: 1999 })).toEqual({
			primary: 'Film',
			secondary: '1999'
		});
	});
	it('labels methods, codecs and channels', () => {
		expect(methodLabel('direct_stream')).toBe('Direct stream');
		expect(methodLabel('weird_value')).toBe('Weird value');
		expect(codecLabel('hevc')).toBe('HEVC');
		expect(codecLabel('vc1')).toBe('VC1');
		expect(channelsLabel(6)).toBe('5.1');
		expect(humanize('ContainerNotSupported')).toBe('Container not supported');
		expect(humanize('video_codec_not_supported')).toBe('Video codec not supported');
	});
});

describe('progress', () => {
	it('computes ETA and progress', () => {
		expect(eta(30_000, 90_000, 1000)).toEqual({ remainingMs: 60_000, endsAt: 61_000 });
		expect(eta(30_000, 0)).toBeNull();
		expect(progressPct(50, 200)).toBe(25);
		expect(progressPct(500, 200)).toBe(100);
		expect(progressPct(5, null)).toBeNull();
	});
});
