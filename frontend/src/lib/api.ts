// Small typed client for the Waywatch API. Same-origin relative URLs only:
// cookies carry the session, and every non-GET request carries X-CSRF-Token.
// The static demo build (VITE_DEMO=1) answers from bundled sample data instead.

import { demoPoster } from './demo/poster.ts';

export class ApiError extends Error {
	readonly status: number;
	readonly code: string;
	readonly hint: string;
	/** Seconds from a Retry-After header, when present. */
	readonly retryAfter: number | null;
	/** The full decoded error body (some errors carry extra fields). */
	readonly body: unknown;

	constructor(
		status: number,
		code: string,
		message: string,
		hint = '',
		retryAfter: number | null = null,
		body: unknown = null
	) {
		super(message);
		this.name = 'ApiError';
		this.status = status;
		this.code = code;
		this.hint = hint;
		this.retryAfter = retryAfter;
		this.body = body;
	}

	/** The endpoint does not exist (yet) on this server build. */
	get isMissing(): boolean {
		return this.status === 404 && this.code === 'not_found_endpoint';
	}
}

let csrfToken = '';
let onUnauthorized: ((path: string, code: string) => void) | null = null;

export function setCsrfToken(token: string): void {
	csrfToken = token;
}

/** The current CSRF token, for requests that cannot go through api (file uploads). */
export function getCsrfToken(): string {
	return csrfToken;
}

/** Registered by the session module; called when an API call returns 401. */
export function setUnauthorizedHandler(fn: (path: string, code: string) => void): void {
	onUnauthorized = fn;
}

export type QueryValue = string | number | boolean | null | undefined;
export type Query = Record<string, QueryValue | QueryValue[]>;

/** Builds "?a=1&b=2", skipping null/undefined/empty values. */
export function qs(params: Query | undefined): string {
	if (!params) return '';
	const sp = new URLSearchParams();
	for (const [k, v] of Object.entries(params)) {
		const values = Array.isArray(v) ? v : [v];
		for (const x of values) {
			if (x === null || x === undefined || x === '' || x === false) continue;
			sp.append(k, x === true ? '1' : String(x));
		}
	}
	const s = sp.toString();
	return s ? `?${s}` : '';
}

export interface RequestOptions {
	query?: Query;
	signal?: AbortSignal;
	/** Do not trigger the global 401 redirect (login, setup, probes). */
	skipAuthRedirect?: boolean;
}

const UNKNOWN_ENDPOINT_MESSAGE = 'No such API endpoint.';

async function request<T>(
	method: string,
	path: string,
	body?: unknown,
	opts: RequestOptions = {}
): Promise<T> {
	if (import.meta.env.VITE_DEMO === '1') {
		const { demoRequest } = await import('./demo/client.ts');
		return demoRequest<T>(method, path, opts.query, opts.signal);
	}
	const headers: Record<string, string> = { Accept: 'application/json' };
	if (body !== undefined) headers['Content-Type'] = 'application/json';
	if (method !== 'GET' && method !== 'HEAD' && csrfToken) headers['X-CSRF-Token'] = csrfToken;

	let res: Response;
	try {
		res = await fetch(path + qs(opts.query), {
			method,
			headers,
			body: body === undefined ? undefined : JSON.stringify(body),
			credentials: 'same-origin',
			signal: opts.signal,
			cache: 'no-store'
		});
	} catch (err) {
		if (err instanceof DOMException && err.name === 'AbortError') throw err;
		throw new ApiError(
			0,
			'network',
			'Cannot reach Waywatch.',
			navigator.onLine
				? 'The server did not respond. It may be restarting; try again in a moment.'
				: 'Your device is offline.'
		);
	}

	const text = await res.text();
	let data: unknown = null;
	if (text) {
		try {
			data = JSON.parse(text);
		} catch {
			data = null;
		}
	}

	if (!res.ok) {
		const e = (data as { error?: { code?: string; message?: string; hint?: string } } | null)
			?.error;
		const retryRaw = res.headers.get('Retry-After');
		const retry = retryRaw && /^\d+$/.test(retryRaw) ? Number(retryRaw) : null;
		let code = e?.code ?? `http_${res.status}`;
		// Distinguish "endpoint not built yet" from "record not found".
		if (res.status === 404 && (!e || e.message === UNKNOWN_ENDPOINT_MESSAGE)) {
			code = 'not_found_endpoint';
		}
		const err = new ApiError(
			res.status,
			code,
			e?.message ?? `Request failed (HTTP ${res.status}).`,
			e?.hint ?? '',
			retry,
			data
		);
		if (res.status === 401 && !opts.skipAuthRedirect && onUnauthorized) {
			onUnauthorized(path, code);
		}
		throw err;
	}
	return data as T;
}

export const api = {
	get: <T>(path: string, opts?: RequestOptions) => request<T>('GET', path, undefined, opts),
	post: <T>(path: string, body: unknown = {}, opts?: RequestOptions) =>
		request<T>('POST', path, body, opts),
	patch: <T>(path: string, body: unknown, opts?: RequestOptions) =>
		request<T>('PATCH', path, body, opts),
	put: <T>(path: string, body: unknown, opts?: RequestOptions) => request<T>('PUT', path, body, opts),
	del: <T>(path: string, opts?: RequestOptions) => request<T>('DELETE', path, undefined, opts)
};

/** Human message for any thrown value. */
export function errorText(err: unknown): { message: string; hint: string } {
	if (err instanceof ApiError) return { message: err.message, hint: err.hint };
	if (err instanceof Error) return { message: err.message, hint: '' };
	return { message: String(err), hint: '' };
}

/** Image proxy URL for an item's artwork. */
export function imageUrl(
	serverId: number,
	itemId: string | null | undefined,
	kind: 'primary' | 'backdrop' | 'thumb' | 'logo' = 'primary',
	width = 300
): string | null {
	if (!itemId) return null;
	if (import.meta.env.VITE_DEMO === '1') return demoPoster(itemId, kind);
	return `/api/v1/images/${serverId}/${encodeURIComponent(itemId)}?kind=${kind}&w=${width}`;
}
