import { describe, expect, it } from 'vitest';
import { slotLevel, slotNote, videoTranscoded } from './streams.ts';

describe('slots', () => {
	it('tells how close a server is to its limit', () => {
		expect(slotLevel(50, 0)).toBe('ok');
		expect(slotLevel(0, 1)).toBe('ok');
		expect(slotLevel(2, 4)).toBe('ok');
		expect(slotLevel(3, 4)).toBe('near');
		expect(slotLevel(90, 100)).toBe('near');
		expect(slotLevel(4, 4)).toBe('full');
	});
	it('writes a note only when it matters', () => {
		expect(slotNote('Silo', 'stream', 2, 4)).toBe('');
		expect(slotNote('Silo', 'stream', 3, 4)).toBe('1 stream slot left on Silo');
		expect(slotNote('Plex', 'video transcode', 3, 3)).toBe('Plex is at its limit of 3 video transcodes');
		expect(slotNote('Plex', 'stream', 7, 6)).toBe('Plex is over its limit of 6 streams (7 running)');
	});
});

describe('videoTranscoded', () => {
	const source = { video_codec: 'hevc', height: 2160 };
	it('follows the decision of the server', () => {
		expect(videoTranscoded({ method: 'transcode', source, transcode: { video_decision: 'copy' } })).toBe(false);
		expect(videoTranscoded({ method: 'transcode', source, transcode: { video_decision: 'transcode' } })).toBe(true);
	});
	it('compares the streams when there is no decision', () => {
		expect(videoTranscoded({ method: 'direct_play', source })).toBe(false);
		expect(videoTranscoded({ method: 'transcode', source })).toBe(false);
		expect(videoTranscoded({ method: 'transcode', source, output: { video_codec: 'HEVC', height: 2160 } })).toBe(false);
		expect(videoTranscoded({ method: 'transcode', source, output: { video_codec: 'h264' } })).toBe(true);
		expect(videoTranscoded({ method: 'transcode', source, output: { video_codec: 'hevc', height: 1080 } })).toBe(true);
	});
});
