// Browser side of the demo build: answers api.ts requests from the router
// instead of the network. Only loaded when VITE_DEMO=1.

import { ApiError, type Query } from '../api.ts';
import { toast } from '../toast.svelte.ts';
import { handle } from './router.ts';

const NO_ENDPOINT = 'No such API endpoint.';

export async function demoRequest<T>(method: string, path: string, query?: Query, signal?: AbortSignal): Promise<T> {
	// A little latency so loading states look real.
	await new Promise((r) => setTimeout(r, 30 + Math.random() * 90));
	if (signal?.aborted) throw new DOMException('Aborted', 'AbortError');
	const res = handle(method, path, query);
	if (res.status >= 400) {
		const e = (res.body as { error?: { code?: string; message?: string } }).error;
		if (e?.code === 'demo_readonly') {
			toast('This is a demo with sample data. Nothing is saved or changed.', 'info');
		}
		const code = res.status === 404 && e?.message === NO_ENDPOINT ? 'not_found_endpoint' : (e?.code ?? `http_${res.status}`);
		throw new ApiError(res.status, code, e?.message ?? `Request failed (HTTP ${res.status}).`, '', null, res.body);
	}
	// Hand out copies: stores mutate what they receive.
	return JSON.parse(JSON.stringify(res.body)) as T;
}
