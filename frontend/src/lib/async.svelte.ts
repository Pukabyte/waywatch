import { api, qs, type Query } from './api.ts';

// Race-safe async loader: the latest run wins, earlier ones are aborted.

// Last answers by request, so returning to a list shows it at once while it
// refreshes. In memory only, and dropped at sign-out.
let remembered = new Map<string, unknown>();
const REMEMBER = 60;

export function forgetAll(): void {
	// A new map: a request still running for the old session keeps the old one.
	remembered = new Map();
}

export class Async<T> {
	data = $state<T | null>(null);
	error = $state<unknown>(null);
	loading = $state(false);
	#ctrl: AbortController | null = null;

	async run(fn: (signal: AbortSignal) => Promise<T>, opts: { keep?: boolean; key?: string } = {}): Promise<void> {
		this.#ctrl?.abort();
		const ctrl = new AbortController();
		this.#ctrl = ctrl;
		this.loading = true;
		if (!opts.keep) this.error = null;
		const { key } = opts;
		const store = remembered;
		if (key && store.has(key)) this.data = store.get(key) as T;
		try {
			const v = await fn(ctrl.signal);
			if (ctrl.signal.aborted) return;
			this.data = v;
			if (key) {
				store.delete(key);
				store.set(key, v);
				if (store.size > REMEMBER) store.delete(store.keys().next().value as string);
			}
			this.error = null;
		} catch (err) {
			if (ctrl.signal.aborted) return;
			this.error = err;
		} finally {
			if (this.#ctrl === ctrl) this.loading = false;
		}
	}

	/** GETs path, showing the previous answer to the same request meanwhile. */
	get(path: string, query?: Query): Promise<void> {
		return this.run((signal) => api.get<T>(path, { query, signal }), { keep: true, key: path + qs(query) });
	}

	abort(): void {
		this.#ctrl?.abort();
	}
}
