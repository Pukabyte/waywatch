// Live numbers for dashboard widgets, read from the shared live stream store.

import { formatTime } from '../format.ts';
import { live, sessionBitrate } from '../live.svelte.ts';
import type { LiveSession } from '../types.ts';

/** Current sessions, on one server or (null) all. */
export function sessionsOn(serverId: number | null): LiveSession[] {
	return live.sessions.filter((s) => !serverId || s.server_id === serverId);
}

/** "as of 12:01:02" while the live stream is not connected, else ''. */
export function liveAsOf(): string {
	return live.status !== 'live' && live.lastUpdate ? `as of ${formatTime(live.lastUpdate, true)}` : '';
}

export function viewerCount(sessions: LiveSession[]): number {
	return new Set(sessions.map((s) => `${s.server_id}:${s.user_id || s.user_name}`)).size;
}

export function totalBitrate(sessions: LiveSession[]): number {
	return sessions.reduce((n, s) => n + sessionBitrate(s), 0);
}
