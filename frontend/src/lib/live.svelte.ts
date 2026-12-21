// Live activity over Server-Sent Events (GET /api/v1/stream) with
// reconnect/backoff. No polling: the stream pushes every change.

import { api, ApiError } from './api.ts';
import type { LiveSession, PlaySummary, ServerSnapshot, SessionsResponse } from './types.ts';
import { toMs } from './format.ts';
import { can } from './session.svelte.ts';

export type LiveStatus = 'idle' | 'connecting' | 'live' | 'reconnecting' | 'offline';

export interface FeedEvent {
	id: number;
	topic: 'play.started' | 'play.stopped' | 'play.paused' | 'play.resumed';
	at: number;
	play: PlaySummary;
}

interface Envelope<T> {
	server_id?: number;
	at?: string;
	data?: T;
}

const MAX_FEED = 40;

class LiveStore {
	snapshots = $state<Record<number, ServerSnapshot>>({});
	status = $state<LiveStatus>('idle');
	/** When live data last arrived (ms). */
	lastUpdate = $state<number | null>(null);
	/** Whether the first snapshot set has arrived. */
	loaded = $state(false);
	feed = $state<FeedEvent[]>([]);
	/** Bumped when server configuration or status changes. */
	serversRev = $state(0);
	/** Set when the caller lacks activity.view. */
	forbidden = $state(false);
	/** Bumped each time the stream (re)connects, so stores can catch up. */
	connections = $state(0);
	/** Whether the stream is running (it needs activity.view or notifications.view). */
	running = $state(false);

	#es: EventSource | null = null;
	#attempt = 0;
	#timer: ReturnType<typeof setTimeout> | null = null;
	#seq = 0;
	#started = false;
	#notificationListeners = new Set<(data: unknown) => void>();

	get sessions(): LiveSession[] {
		const out: LiveSession[] = [];
		for (const snap of Object.values(this.snapshots)) {
			for (const s of snap.sessions ?? []) out.push(s);
		}
		return out.sort((a, b) => (toMs(a.started_at) ?? 0) - (toMs(b.started_at) ?? 0));
	}

	get servers(): ServerSnapshot[] {
		return Object.values(this.snapshots).sort((a, b) => a.server_name.localeCompare(b.server_name));
	}

	/** Subscribes to the notification topic; returns an unsubscribe function. */
	onNotification(fn: (data: unknown) => void): () => void {
		this.#notificationListeners.add(fn);
		return () => this.#notificationListeners.delete(fn);
	}

	start(): void {
		if (this.#started || typeof window === 'undefined') return;
		this.#started = true;
		this.running = true;
		window.addEventListener('online', this.#onOnline);
		window.addEventListener('offline', this.#onOffline);
		if (!navigator.onLine) {
			this.status = 'offline';
			return;
		}
		this.#connect();
	}

	stop(): void {
		this.#started = false;
		this.running = false;
		window.removeEventListener('online', this.#onOnline);
		window.removeEventListener('offline', this.#onOffline);
		this.#close();
		if (this.#timer) clearTimeout(this.#timer);
		this.#timer = null;
		this.status = 'idle';
		this.snapshots = {};
		this.loaded = false;
		this.feed = [];
	}

	/** Re-read all snapshots (after reconnect or a server config change). */
	async resync(): Promise<void> {
		// Accounts with only notifications.view stream notifications, not sessions.
		if (!can('activity.view')) return;
		try {
			const res = await api.get<SessionsResponse>('/api/v1/sessions');
			const next: Record<number, ServerSnapshot> = {};
			for (const s of res.servers) next[s.server_id] = s;
			this.snapshots = next;
			this.loaded = true;
			this.lastUpdate = Date.now();
		} catch (err) {
			if (err instanceof ApiError && err.status === 403) this.forbidden = true;
		}
	}

	#onOnline = () => {
		if (!this.#started) return;
		this.#attempt = 0;
		this.#connect();
	};

	#onOffline = () => {
		this.#close();
		if (this.#timer) clearTimeout(this.#timer);
		this.status = 'offline';
	};

	#close(): void {
		this.#es?.close();
		this.#es = null;
	}

	#connect(): void {
		this.#close();
		if (this.#timer) clearTimeout(this.#timer);
		this.status = this.#attempt === 0 && !this.loaded ? 'connecting' : 'reconnecting';
		if (import.meta.env.VITE_DEMO === '1') {
			// Static demo build: a simulated stream, no network.
			void import('./demo/stream.ts').then(({ DemoStream }) => {
				if (this.#started && this.#es === null) this.#wire(new DemoStream() as unknown as EventSource);
			});
			return;
		}
		this.#wire(new EventSource('/api/v1/stream', { withCredentials: true }));
	}

	#wire(es: EventSource): void {
		this.#es = es;

		es.onopen = () => {
			this.#attempt = 0;
			this.status = 'live';
			this.forbidden = false;
			this.connections++;
			void this.resync();
		};
		es.onerror = () => {
			if (this.#es !== es) return;
			this.#close();
			void this.#recover();
		};
		es.addEventListener('sessions', (e) => this.#onSessions(e as MessageEvent<string>));
		for (const topic of ['play.started', 'play.stopped', 'play.paused', 'play.resumed'] as const) {
			es.addEventListener(topic, (e) => this.#onPlay(topic, e as MessageEvent<string>));
		}
		es.addEventListener('server.status', (e) => this.#onServerStatus(e as MessageEvent<string>));
		es.addEventListener('notification', (e) => {
			const env = this.#parse<Envelope<unknown>>(e as MessageEvent<string>);
			if (!env?.data) return;
			for (const fn of this.#notificationListeners) fn(env.data);
		});
		es.addEventListener('server.changed', () => {
			this.serversRev++;
			void this.resync();
		});
	}

	async #recover(): Promise<void> {
		if (!this.#started) return;
		if (!navigator.onLine) {
			this.status = 'offline';
			return;
		}
		this.status = 'reconnecting';
		// EventSource hides HTTP status; probe to tell auth errors from outages.
		try {
			await api.get('/api/v1/auth/me');
		} catch (err) {
			if (err instanceof ApiError && err.status === 401) {
				this.stop();
				return; // the API client redirects to /login
			}
		}
		this.#attempt++;
		const base = Math.min(30_000, 1000 * 2 ** Math.min(this.#attempt - 1, 5));
		const delay = base / 2 + Math.random() * (base / 2);
		this.#timer = setTimeout(() => this.#connect(), delay);
	}

	#parse<T>(e: MessageEvent<string>): T | null {
		try {
			return JSON.parse(e.data) as T;
		} catch {
			return null;
		}
	}

	#onSessions(e: MessageEvent<string>): void {
		const raw = this.#parse<ServerSnapshot | Envelope<ServerSnapshot>>(e);
		if (!raw) return;
		// Initial events are bare snapshots; later ones are wrapped.
		const snap = 'data' in raw && raw.data ? raw.data : (raw as ServerSnapshot);
		if (typeof snap.server_id !== 'number') return;
		this.snapshots[snap.server_id] = snap;
		this.loaded = true;
		this.lastUpdate = Date.now();
	}

	#onPlay(topic: FeedEvent['topic'], e: MessageEvent<string>): void {
		const env = this.#parse<Envelope<PlaySummary>>(e);
		if (!env?.data) return;
		this.feed.unshift({ id: ++this.#seq, topic, at: toMs(env.at) ?? Date.now(), play: env.data });
		if (this.feed.length > MAX_FEED) this.feed.length = MAX_FEED;
		this.lastUpdate = Date.now();
	}

	#onServerStatus(e: MessageEvent<string>): void {
		const env = this.#parse<Envelope<{ status: string; message?: string }>>(e);
		if (!env?.server_id || !env.data) return;
		const snap = this.snapshots[env.server_id];
		if (snap) {
			snap.status = env.data.status;
			snap.message = env.data.message ?? '';
		}
		this.serversRev++;
		this.lastUpdate = Date.now();
	}
}

export const live = new LiveStore();

/** Position interpolated from the last observation while playing. */
export function livePosition(s: LiveSession, observedAt: number | null, now: number): number {
	let pos = s.position_ms;
	if (s.state === 'playing' && observedAt) pos += Math.max(0, now - observedAt);
	const dur = s.item.duration_ms;
	return dur && dur > 0 ? Math.min(pos, dur) : pos;
}

/** Bitrate being delivered (output if reported, else source). */
export function sessionBitrate(s: LiveSession): number {
	return s.output?.bitrate || s.source?.bitrate || 0;
}
