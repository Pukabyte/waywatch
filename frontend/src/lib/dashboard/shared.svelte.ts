// Data shared by dashboard widgets. Widgets that need the same API resource
// (same path and query) share one request and one result: a dashboard with
// three "Recently watched" widgets fetches history once. Live data comes from
// the live stream store and needs no requests at all.
//
// Nothing here polls. Results are refreshed when something actually changes
// (see invalidate, called from the dashboard on live events).

import { untrack } from 'svelte';
import { api, qs, type Query } from '../api.ts';
import { directory, scope } from '../directory.svelte.ts';
import { live } from '../live.svelte.ts';
import type { SettingValue } from './layout.ts';

/** A released entry is kept this long, so re-rendering a widget (entering
 * edit mode, moving it) reuses the result instead of fetching again. */
const KEEP_MS = 30_000;
/** A kept entry that is picked up again after this long is refreshed. */
const FRESH_MS = 15_000;

class Entry<T> {
	data = $state<T | null>(null);
	error = $state<unknown>(null);
	loading = $state(false);
	refs = 0;
	loadedAt = 0;
	dropTimer: ReturnType<typeof setTimeout> | null = null;
	#ctrl: AbortController | null = null;

	constructor(
		readonly key: string,
		readonly path: string,
		readonly query: Query | undefined
	) {}

	async load(): Promise<void> {
		this.#ctrl?.abort();
		const ctrl = new AbortController();
		this.#ctrl = ctrl;
		this.loading = true;
		try {
			const v = await api.get<T>(this.path, { query: this.query, signal: ctrl.signal });
			if (ctrl.signal.aborted) return;
			this.data = v;
			this.error = null;
			this.loadedAt = Date.now();
		} catch (err) {
			if (ctrl.signal.aborted) return;
			this.error = err;
		} finally {
			if (this.#ctrl === ctrl) {
				this.loading = false;
				this.#ctrl = null;
			}
		}
	}

	abort(): void {
		this.#ctrl?.abort();
		this.#ctrl = null;
		this.loading = false;
	}
}

const entries = new Map<string, Entry<unknown>>();

function acquire<T>(path: string, query: Query | undefined): Entry<T> {
	const key = path + qs(query);
	let e = entries.get(key) as Entry<T> | undefined;
	if (!e) {
		e = new Entry<T>(key, path, query);
		entries.set(key, e as Entry<unknown>);
		e.refs++;
		void e.load();
		return e;
	}
	if (e.dropTimer) {
		clearTimeout(e.dropTimer);
		e.dropTimer = null;
	}
	if (e.refs === 0 && !e.loading && (e.error || Date.now() - e.loadedAt > FRESH_MS)) void e.load();
	e.refs++;
	return e;
}

function release(e: Entry<unknown>): void {
	e.refs = Math.max(0, e.refs - 1);
	if (e.refs > 0) return;
	e.dropTimer = setTimeout(() => {
		if (e.refs > 0) return;
		e.abort();
		entries.delete(e.key);
	}, KEEP_MS);
}

/**
 * Reloads every shared result whose path starts with prefix (keeping the
 * old result on screen until the new one arrives). Results nobody is using
 * are dropped instead.
 */
export function invalidate(prefix: string): void {
	for (const e of [...entries.values()]) {
		if (!e.path.startsWith(prefix)) continue;
		if (e.refs > 0) void e.load();
		else {
			if (e.dropTimer) clearTimeout(e.dropTimer);
			e.abort();
			entries.delete(e.key);
		}
	}
}

export interface Shared<T> {
	readonly data: T | null;
	readonly error: unknown;
	readonly loading: boolean;
	retry(): void;
}

/**
 * Subscribes the calling component to a shared API resource. spec is
 * re-evaluated when its reactive inputs change; return null to load nothing.
 * Call during component initialisation.
 */
export function useShared<T>(spec: () => { path: string; query?: Query } | null): Shared<T> {
	let entry = $state<Entry<T> | null>(null);
	$effect(() => {
		const s = spec();
		if (!s) {
			entry = null;
			return;
		}
		// Only spec's inputs are dependencies, not the entry's own state.
		const e = untrack(() => acquire<T>(s.path, s.query));
		entry = e;
		return () => release(e as Entry<unknown>);
	});
	return {
		get data() {
			return entry?.data ?? null;
		},
		get error() {
			return entry?.error ?? null;
		},
		get loading() {
			return entry ? entry.loading || (entry.data === null && entry.error === null) : true;
		},
		retry() {
			void entry?.load();
		}
	};
}

/** Number of shared results currently held (for tests and diagnostics). */
export function sharedCount(): number {
	return entries.size;
}

// ---------------------------------------------------------------- server filter

/** Whether the list of servers the viewer can see is known yet. */
function serversKnown(): boolean {
	return directory.list !== null || live.loaded;
}

/**
 * The server a widget shows: its own fixed server when it has one (and that
 * server still exists), else the page's server filter. null means all.
 */
export function widgetServer(setting: SettingValue | undefined): number | null {
	if (typeof setting === 'number') {
		if (!serversKnown() || directory.options.some((o) => o.id === setting)) return setting;
	}
	return scope.serverId;
}

/** The fixed server's name, for a note on the widget; '' when it follows the page. */
export function fixedServerNote(setting: SettingValue | undefined): string {
	if (typeof setting !== 'number') return '';
	if (serversKnown() && !directory.options.some((o) => o.id === setting)) {
		return 'Its server no longer exists; showing the page filter.';
	}
	return directory.name(setting);
}

/** A query time rounded to the minute, so widgets mounted together share a request. */
export function minuteCeil(ms: number = Date.now()): number {
	return Math.ceil(ms / 60_000) * 60_000;
}
