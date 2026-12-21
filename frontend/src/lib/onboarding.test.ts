import { describe, expect, it } from 'vitest';
import { buildSteps, parseRemembered, PROVIDER_HINTS, preselectedSource, recommendedImportSource, shouldShow } from './onboarding.ts';

const all = { manageServers: true, importHistory: true, manageNotifications: true };

describe('buildSteps', () => {
	it('offers every step to a full administrator', () => {
		expect(buildSteps(false, all).map((s) => s.id)).toEqual(['server', 'import', 'notify']);
	});
	it('skips steps the account may not use', () => {
		expect(buildSteps(false, { ...all, importHistory: false }).map((s) => s.id)).toEqual(['server', 'notify']);
		expect(buildSteps(false, { manageServers: false, importHistory: false, manageNotifications: false })).toEqual([]);
	});
	it('marks the server step done once a server exists', () => {
		expect(buildSteps(true, all)[0].done).toBe(true);
	});
});

describe('parseRemembered', () => {
	it('defaults on missing or broken data', () => {
		expect(parseRemembered(null)).toEqual({ started: false, dismissed: false });
		expect(parseRemembered('{nope')).toEqual({ started: false, dismissed: false });
	});
	it('reads the stored flags', () => {
		expect(parseRemembered('{"started":true,"dismissed":true}')).toEqual({ started: true, dismissed: true });
	});
});

describe('shouldShow', () => {
	const none = { started: false, dismissed: false };
	const steps = buildSteps(false, all);
	it('waits for the server list', () => {
		expect(shouldShow(null, none, steps)).toBe(false);
	});
	it('shows with no servers until dismissed', () => {
		expect(shouldShow(0, none, steps)).toBe(true);
		expect(shouldShow(0, { ...none, dismissed: true }, steps)).toBe(false);
	});
	it('leaves an Overview with servers unchanged unless the checklist was started', () => {
		expect(shouldShow(2, none, buildSteps(true, all))).toBe(false);
		expect(shouldShow(2, { started: true, dismissed: false }, buildSteps(true, all))).toBe(true);
	});
	it('shows nothing when there are no steps', () => {
		expect(shouldShow(0, none, [])).toBe(false);
	});
});

describe('PROVIDER_HINTS', () => {
	it('covers every provider once', () => {
		expect(PROVIDER_HINTS.map((p) => p.provider).sort()).toEqual(['emby', 'jellyfin', 'plex', 'silo']);
	});
});

describe('detected steps', () => {
	it('ticks import and notify only when detected', () => {
		expect(buildSteps(true, all).map((s) => s.done)).toEqual([true, false, false]);
		expect(buildSteps(true, all, { imported: true, hasChannel: true }).map((s) => s.done)).toEqual([true, true, true]);
		expect(buildSteps(true, all, { imported: false }).map((s) => s.done)).toEqual([true, false, false]);
	});
});

describe('import source preselection', () => {
	it('recommends the server source for every provider', () => {
		for (const p of ['jellyfin', 'emby', 'plex', 'silo'] as const) expect(recommendedImportSource(p)).toBe('server_pull');
		expect(recommendedImportSource(undefined)).toBeNull();
	});
	it('ignores unknown ids', () => {
		const known = ['server_pull', 'jellystat'];
		expect(preselectedSource('jellystat', known)).toBe('jellystat');
		expect(preselectedSource('nope', known)).toBeNull();
		expect(preselectedSource(null, known)).toBeNull();
	});
});
