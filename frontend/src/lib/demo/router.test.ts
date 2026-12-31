import { describe, expect, it } from 'vitest';
import { handle } from './router.ts';

const NOW = Date.UTC(2026, 5, 15, 18, 0, 0);
const get = (path: string, q = {}) => handle('GET', path, q, NOW);
const body = <T>(path: string, q = {}) => {
	const r = get(path, q);
	expect(r.status).toBe(200);
	return r.body as T;
};

describe('demo router', () => {
	it('signs in as an administrator without setup', () => {
		expect(body<{ setup_required: boolean }>('/api/v1/setup/status').setup_required).toBe(false);
		const me = body<{ account: { permissions: string[] }; csrf_token: string }>('/api/v1/auth/me');
		expect(me.account.permissions).toContain('*');
		expect(me.csrf_token).not.toBe('');
	});

	it('serves live sessions, some transcoding, whose playheads advance', () => {
		type Res = { servers: { sessions: { id: string; method: string; state: string; position_ms: number }[] }[] };
		const a = body<Res>('/api/v1/sessions').servers.flatMap((s) => s.sessions);
		expect(a.length).toBeGreaterThanOrEqual(4);
		expect(a.some((s) => s.method === 'transcode')).toBe(true);
		expect(a.some((s) => s.state === 'paused')).toBe(true);
		const later = (handle('GET', '/api/v1/sessions', {}, NOW + 60_000).body as Res).servers.flatMap((s) => s.sessions);
		const playing = a.find((s) => s.state === 'playing')!;
		const moved = later.find((s) => s.id === playing.id)!;
		expect(moved.position_ms - playing.position_ms).toBe(60_000);
	});

	it('answers history with filters and paging', () => {
		const all = body<{ total: number; items: { id: number; play_method: string; server_id: number }[] }>('/api/v1/history', { limit: 10 });
		expect(all.items).toHaveLength(10);
		expect(all.total).toBeGreaterThan(100);
		const tc = body<{ items: { play_method: string }[] }>('/api/v1/history', { method: 'transcode', limit: 50 });
		expect(tc.items.length).toBeGreaterThan(0);
		expect(tc.items.every((r) => r.play_method === 'transcode')).toBe(true);
		const one = body<{ play: { id: number } }>(`/api/v1/history/${all.items[0]!.id}`);
		expect(one.play.id).toBe(all.items[0]!.id);
	});

	it('keeps analytics consistent with history', () => {
		const q = { from: NOW - 30 * 86_400_000, to: NOW };
		const s = body<{ plays: number; direct_play: number; direct_stream: number; transcode: number }>('/api/v1/stats/summary', q);
		expect(s.direct_play + s.direct_stream + s.transcode).toBe(s.plays);
		const ts = body<{ points: { plays: number }[] }>('/api/v1/stats/timeseries', { ...q, bucket: 'day' });
		expect(ts.points.reduce((n, p) => n + p.plays, 0)).toBe(s.plays);
		const bd = body<{ items: { key: string; plays: number }[] }>('/api/v1/stats/breakdown', { ...q, dimension: 'hour_of_day', limit: 24 });
		expect(bd.items.reduce((n, i) => n + i.plays, 0)).toBe(s.plays);
		const heat = body<{ items: { plays: number }[] }>('/api/v1/stats/breakdown', { ...q, dimension: 'day_hour', limit: 10 });
		expect(heat.items.reduce((n, i) => n + i.plays, 0)).toBe(s.plays);
		expect(body<{ items: unknown[] }>('/api/v1/stats/top', { ...q, kind: 'movie', limit: 5 }).items.length).toBeGreaterThan(0);
		expect(body<{ points: unknown[] }>('/api/v1/stats/concurrency', { ...q, bucket: 'day' }).points.length).toBeGreaterThan(0);
	});

	it('serves servers, users, people, libraries and notifications', () => {
		expect(body<{ servers: { id: number }[] }>('/api/v1/servers').servers).toHaveLength(3);
		const users = body<{ total: number; items: { id: number }[] }>('/api/v1/users');
		expect(users.total).toBe(users.items.length);
		const u = body<{ user: { id: number }; recent: unknown[] }>(`/api/v1/users/${users.items[0]!.id}`);
		expect(u.recent.length).toBeGreaterThan(0);
		const seen = body<{ total: number; items: { last_seen: number }[] }>(`/api/v1/users/${users.items[0]!.id}/addresses`);
		expect(seen.total).toBeGreaterThan(0);
		expect(seen.items).toEqual(seen.items.toSorted((a, b) => b.last_seen - a.last_seen));
		expect(body<{ items: { accounts: unknown[] }[] }>('/api/v1/people').items[0]!.accounts.length).toBeGreaterThan(0);
		expect(body<{ items: unknown[] }>('/api/v1/libraries').items.length).toBeGreaterThan(0);
		const found = body<{ total: number; items: { title: string }[] }>('/api/v1/library/items', { type: 'series', q: 'harbor' });
		expect(found.items.every((i) => i.title === 'Harbor Lights')).toBe(true);
		expect(found.total).toBeGreaterThan(0);
		expect(body<{ items: unknown[] }>('/api/v1/people/directory').items.length).toBeGreaterThan(0);
		for (const path of ['/api/v1/users', '/api/v1/people/directory']) {
			const plays = (sort: string) => body<{ items: { plays: number }[] }>(path, { sort, limit: 500 }).items.map((u) => u.plays);
			expect(plays('plays_desc')).toEqual(plays('plays_desc').toSorted((a, b) => b - a));
			expect(plays('plays_asc')).toEqual(plays('plays_desc').toSorted((a, b) => a - b));
		}
		const inbox = body<{ notifications: { read: boolean }[]; unread: number }>('/api/v1/notifications/inbox');
		expect(inbox.unread).toBe(inbox.notifications.filter((n) => !n.read).length);
		expect(body<{ servers: unknown[] }>('/api/v1/uptime', { days: 30 }).servers).toHaveLength(3);
	});

	it('refuses every write with a demo error', () => {
		for (const m of ['POST', 'PUT', 'PATCH', 'DELETE']) {
			const r = handle(m, '/api/v1/servers', {}, NOW);
			expect(r.status).toBe(403);
			expect((r.body as { error: { code: string } }).error.code).toBe('demo_readonly');
		}
	});

	it('answers unknown endpoints with the "no such endpoint" 404', () => {
		const r = get('/api/v1/nothing/here');
		expect(r.status).toBe(404);
		expect((r.body as { error: { message: string } }).error.message).toBe('No such API endpoint.');
	});
});
