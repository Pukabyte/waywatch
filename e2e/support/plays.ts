// Records finished plays the way they happen for real: sessions appear on the
// fake Jellyfin fixture, Waywatch observes them while polling, and they end.

import { expect } from '@playwright/test';
import type { Api, Server } from './api.ts';
import { nearlyFinished, setSessions, type SessionSpec } from './fake.ts';

export interface Showcase {
	key: string;
	server: Server;
	/** Waywatch's id of a media user with a finished play. */
	userId: number;
	userName: string;
	/** A finished play. */
	playId: number;
	/** Title of the session left playing. */
	liveTitle: string;
}

/**
 * Gives every page something to render: a server with a finished play in
 * history and one session still playing. Call `stopShowcase` afterwards.
 */
export async function seedShowcase(api: Api, key: string): Promise<Showcase> {
	const server = await api.addFakeServer(key, `Showcase ${key}`);
	const userName = `viewer-${key}`;
	await recordPlays(api, server, key, [{ id: 'done', user: userName, title: 'E2E Showcase Finished', device: 'Firefox' }]);
	const playId = (await api.history(server.id)).items[0].id;
	const liveTitle = 'E2E Showcase Playing';
	await setSessions(key, [{ id: 'live', user: userName, title: liveTitle, method: 'Transcode', position_pct: 40 }]);
	await expect.poll(() => api.liveTitles(server.id), { timeout: 30_000 }).toEqual([liveTitle]);
	const users = await api.get<{ items: { id: number; name: string }[] }>(`/api/v1/users?server_id=${server.id}&q=${userName}`);
	const user = users.items.find((u) => u.name === userName);
	if (!user) throw new Error(`media user ${userName} not recorded`);
	return { key, server, userId: user.id, userName, playId, liveTitle };
}

export async function stopShowcase(showcase: Showcase | undefined): Promise<void> {
	if (showcase) await setSessions(showcase.key, []);
}

/** Plays `sessions` on fake server `key` until Waywatch sees them, then stops them and waits for history. */
export async function recordPlays(api: Api, server: Server, key: string, sessions: SessionSpec[]): Promise<void> {
	const before = (await api.history(server.id)).total;
	const specs = sessions.map(nearlyFinished);
	await setSessions(key, specs);
	await expect
		.poll(() => api.liveTitles(server.id), { message: 'Waywatch sees the sessions', timeout: 30_000 })
		.toEqual(specs.map((s) => s.title).sort());
	await setSessions(key, []);
	await expect
		.poll(async () => (await api.history(server.id)).total, { message: 'plays reach history', timeout: 30_000 })
		.toBe(before + sessions.length);
}
