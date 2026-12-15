// Race-safe async loader: the latest run wins, earlier ones are aborted.

export class Async<T> {
	data = $state<T | null>(null);
	error = $state<unknown>(null);
	loading = $state(false);
	#ctrl: AbortController | null = null;

	async run(fn: (signal: AbortSignal) => Promise<T>, opts: { keep?: boolean } = {}): Promise<void> {
		this.#ctrl?.abort();
		const ctrl = new AbortController();
		this.#ctrl = ctrl;
		this.loading = true;
		if (!opts.keep) this.error = null;
		try {
			const v = await fn(ctrl.signal);
			if (ctrl.signal.aborted) return;
			this.data = v;
			this.error = null;
		} catch (err) {
			if (ctrl.signal.aborted) return;
			this.error = err;
		} finally {
			if (this.#ctrl === ctrl) this.loading = false;
		}
	}

	abort(): void {
		this.#ctrl?.abort();
	}
}
