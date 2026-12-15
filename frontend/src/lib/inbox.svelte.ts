// In-app notifications for the signed-in account: the newest items and the
// unread count. New items arrive over the live stream's notification topic.
// The stream needs activity.view; without it the count is refreshed when the
// tab regains focus and once a minute while it is visible.

import { api, ApiError } from './api.ts';
import { live } from './live.svelte.ts';
import type { InboxItem, InboxResponse } from './notifications.ts';

const RECENT = 20;
const FALLBACK_POLL_MS = 60_000;

function isInboxItem(v: unknown): v is InboxItem {
	const o = v as InboxItem | null;
	return !!o && typeof o.id === 'number' && typeof o.title === 'string';
}

class Inbox {
	items = $state<InboxItem[]>([]);
	unread = $state(0);
	loaded = $state(false);
	loading = $state(false);
	error = $state<unknown>(null);
	/** Bumped when items are added or read, for pages listing the inbox. */
	rev = $state(0);

	#started = false;
	#unsubscribe: (() => void) | null = null;
	#timer: ReturnType<typeof setInterval> | null = null;
	#lastConnections = 0;

	start(): void {
		if (this.#started || typeof window === 'undefined') return;
		this.#started = true;
		this.#unsubscribe = live.onNotification((data) => this.#onLive(data));
		this.#lastConnections = live.connections;
		window.addEventListener('focus', this.#onFocus);
		document.addEventListener('visibilitychange', this.#onFocus);
		this.#timer = setInterval(() => {
			if (!live.running && document.visibilityState === 'visible') void this.refresh();
		}, FALLBACK_POLL_MS);
		void this.refresh();
	}

	stop(): void {
		this.#started = false;
		this.#unsubscribe?.();
		this.#unsubscribe = null;
		window.removeEventListener('focus', this.#onFocus);
		document.removeEventListener('visibilitychange', this.#onFocus);
		if (this.#timer) clearInterval(this.#timer);
		this.#timer = null;
		this.items = [];
		this.unread = 0;
		this.loaded = false;
	}

	/** Called by the layout when the stream reconnects: catch up on missed items. */
	syncAfterReconnect(): void {
		if (!this.#started || live.connections === this.#lastConnections) return;
		const first = this.#lastConnections === 0;
		this.#lastConnections = live.connections;
		if (!first) void this.refresh();
	}

	#onFocus = () => {
		if (!live.running && document.visibilityState === 'visible') void this.refresh();
	};

	#onLive(data: unknown): void {
		if (!isInboxItem(data)) return;
		if (this.items.some((n) => n.id === data.id)) return;
		const item = { ...data, read: false };
		this.items = [item, ...this.items].slice(0, RECENT);
		this.unread++;
		this.rev++;
	}

	async refresh(): Promise<void> {
		this.loading = true;
		try {
			const res = await api.get<InboxResponse>('/api/v1/notifications/inbox', { query: { limit: RECENT } });
			this.items = res.notifications ?? [];
			this.unread = res.unread ?? 0;
			this.error = null;
			this.loaded = true;
		} catch (err) {
			this.error = err;
			if (err instanceof ApiError && err.status === 403) this.loaded = true;
		} finally {
			this.loading = false;
		}
	}

	/** Marks the given ids read. Throws ApiError on failure. */
	async markRead(ids: number[]): Promise<void> {
		if (ids.length === 0) return;
		const res = await api.post<{ ok: boolean; marked: number }>('/api/v1/notifications/inbox/read', { ids });
		const set = new Set(ids);
		this.items = this.items.map((n) => (set.has(n.id) ? { ...n, read: true } : n));
		this.unread = Math.max(0, this.unread - (res.marked ?? 0));
		this.rev++;
	}

	async markAllRead(): Promise<void> {
		await api.post('/api/v1/notifications/inbox/read', { all: true });
		this.items = this.items.map((n) => ({ ...n, read: true }));
		this.unread = 0;
		this.rev++;
	}
}

export const inbox = new Inbox();
