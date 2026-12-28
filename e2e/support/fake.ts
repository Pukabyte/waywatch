// Client for the control channel of the fake Jellyfin TEST FIXTURE
// (e2e/fakejellyfin). It changes what the fixture reports from GET /Sessions;
// Waywatch picks the change up through its normal polling.

import { env } from './env.ts';

/** Mirrors SessionSpec in e2e/fakejellyfin/fake.go. */
export interface SessionSpec {
	id: string;
	user?: string;
	kind?: 'movie' | 'episode';
	title: string;
	series?: string;
	season?: number;
	episode?: number;
	paused?: boolean;
	method?: 'DirectPlay' | 'DirectStream' | 'Transcode';
	/** Starting position as a percentage of the runtime. */
	position_pct?: number;
	runtime_minutes?: number;
	client?: string;
	device?: string;
	remote_address?: string;
	/** Path of the played file. */
	file?: string;
}

export interface FakeCommands {
	messages: { session_id: string; header: string; text: string }[];
	stopped: string[];
}

/**
 * Calls the fixture's control channel. Both calls are idempotent, so a request
 * whose connection could not be opened is retried (loopback connects on
 * Windows occasionally time out); any HTTP response is final.
 */
async function control(path: string, init?: RequestInit): Promise<Response> {
	for (let attempt = 1; ; attempt++) {
		try {
			return await fetch(`${env.fakeUrl}/control/${path}`, init);
		} catch (err) {
			const cause = String((err as { cause?: unknown }).cause ?? err);
			if (attempt >= 3 || !/\bconnect (ECONNREFUSED|ETIMEDOUT|ECONNRESET)\b/.test(cause)) throw err;
			await new Promise((r) => setTimeout(r, 250 * attempt));
		}
	}
}

/** Replaces the playing sessions of fake server `key`. */
export async function setSessions(key: string, sessions: SessionSpec[]): Promise<void> {
	const res = await control(`${key}/sessions`, {
		method: 'PUT',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(sessions)
	});
	if (res.status !== 204) throw new Error(`fixture control: HTTP ${res.status} ${await res.text()}`);
}

/** Stop and message commands fake server `key` has received from Waywatch. */
export async function commands(key: string): Promise<FakeCommands> {
	const res = await control(`${key}/commands`);
	if (!res.ok) throw new Error(`fixture control: HTTP ${res.status}`);
	return (await res.json()) as FakeCommands;
}

/**
 * A play that ends "completed": it starts near the end of the runtime, so it
 * is kept in history even though the test only watches a few seconds of it.
 */
export function nearlyFinished(spec: SessionSpec): SessionSpec {
	return { position_pct: 95, ...spec };
}

/** Mirrors LibraryItemSpec in e2e/fakejellyfin/library.go. */
export interface LibraryItemSpec {
	kind?: 'movie' | 'episode';
	title: string;
	series?: string;
	season?: number;
	episode?: number;
	year?: number;
	/** File size in MiB; 0 or absent = not reported. */
	size_mb?: number;
	resolution?: '4k' | '1080p';
	genres?: string[];
	actors?: string[];
	imdb?: string;
}

/** Replaces the library items of fake server `key`. */
export async function setLibrary(key: string, items: LibraryItemSpec[]): Promise<void> {
	const res = await control(`${key}/library`, {
		method: 'PUT',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(items)
	});
	if (res.status !== 204) throw new Error(`fixture control: HTTP ${res.status} ${await res.text()}`);
}
