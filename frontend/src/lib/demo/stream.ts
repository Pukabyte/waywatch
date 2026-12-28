// A stand-in for EventSource('/api/v1/stream') in the demo build: it replays
// the sample sessions every few seconds (playheads advance with the clock)
// and now and then announces a play, like the real stream does.

import type { ServerSnapshot } from '../types.ts';
import { handle } from './router.ts';

type Listener = (e: MessageEvent<string>) => void;

const SNAPSHOT_EVERY_MS = 4000;
const FEED_EVERY_MS = 23_000;

export class DemoStream {
	onopen: ((e: Event) => void) | null = null;
	onerror: ((e: Event) => void) | null = null;
	readonly #listeners = new Map<string, Set<Listener>>();
	#timers: ReturnType<typeof setTimeout | typeof setInterval>[] = [];
	#closed = false;

	constructor() {
		this.#timers.push(
			setTimeout(() => {
				if (this.#closed) return;
				this.onopen?.(new Event('open'));
				this.#snapshots(false);
			}, 150)
		);
		this.#timers.push(setInterval(() => this.#snapshots(true), SNAPSHOT_EVERY_MS));
		this.#timers.push(setInterval(() => this.#playEvent(), FEED_EVERY_MS));
	}

	addEventListener(type: string, fn: Listener): void {
		let set = this.#listeners.get(type);
		if (!set) this.#listeners.set(type, (set = new Set()));
		set.add(fn);
	}

	close(): void {
		this.#closed = true;
		for (const t of this.#timers) {
			clearTimeout(t);
			clearInterval(t);
		}
		this.#timers = [];
	}

	#emit(type: string, payload: unknown): void {
		if (this.#closed) return;
		const ev = new MessageEvent(type, { data: JSON.stringify(payload) });
		for (const fn of this.#listeners.get(type) ?? []) fn(ev);
	}

	#snapshots(wrapped: boolean): void {
		const res = handle('GET', '/api/v1/sessions').body as { servers: ServerSnapshot[] };
		for (const snap of res.servers) {
			this.#emit('sessions', wrapped ? { server_id: snap.server_id, at: new Date().toISOString(), data: snap } : snap);
		}
	}

	#playEvent(): void {
		const hist = handle('GET', '/api/v1/history', { limit: 40 }).body as {
			items: { id: number; server_id: number; server_name: string; media_user_id: number | null; user_name: string; title: string; series_title: string; item_type: string; client: string; device_name: string; play_method: string; watched_ms: number; outcome: string | null; completion_pct: number | null }[];
		};
		const r = hist.items[Math.floor(Math.random() * hist.items.length)];
		if (!r) return;
		const topic = Math.random() < 0.5 ? 'play.started' : 'play.stopped';
		this.#emit(topic, {
			server_id: r.server_id,
			at: new Date().toISOString(),
			data: {
				play_id: r.id,
				server_id: r.server_id,
				server_name: r.server_name,
				media_user_id: r.media_user_id ?? undefined,
				user_name: r.user_name,
				title: r.title,
				series_title: r.series_title || undefined,
				item_type: r.item_type,
				client: r.client,
				device_name: r.device_name,
				method: r.play_method,
				watched_ms: topic === 'play.started' ? 0 : r.watched_ms,
				outcome: topic === 'play.started' ? undefined : (r.outcome ?? undefined),
				completion_pct: topic === 'play.started' ? undefined : (r.completion_pct ?? undefined)
			}
		});
	}
}
