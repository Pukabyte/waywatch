// Thin Waywatch API client for test setup and for asserting server-side
// behaviour. Cookie sessions send X-CSRF-Token on writes, like the UI does.

import { expect, type APIRequestContext, type APIResponse } from '@playwright/test';
import { env } from './env.ts';

export interface Server {
	id: number;
	name: string;
	provider: string;
	url: string;
	status: string;
}

export class Api {
	private csrf = '';

	constructor(readonly request: APIRequestContext) {}

	/** Wraps a cookie-authenticated request context and fetches its CSRF token. */
	static async forSession(request: APIRequestContext): Promise<Api> {
		const api = new Api(request);
		const res = await api.raw('GET', '/api/v1/auth/me');
		expect(res.status(), 'session is signed in').toBe(200);
		api.csrf = ((await res.json()) as { csrf_token: string }).csrf_token;
		return api;
	}

	private headers(): Record<string, string> {
		return this.csrf ? { 'X-CSRF-Token': this.csrf } : {};
	}

	async raw(method: 'GET' | 'POST' | 'PATCH' | 'DELETE', path: string, data?: unknown): Promise<APIResponse> {
		// A connection that never reaches the server (refused or timed out
		// before any HTTP exchange) is retried a few times; it says nothing
		// about the app. Every HTTP response, error or not, is returned as is.
		for (let attempt = 1; ; attempt++) {
			try {
				return await this.request.fetch(path, { method, data, headers: method === 'GET' ? {} : this.headers() });
			} catch (err) {
				if (attempt >= 3 || !/\bconnect (ECONNREFUSED|ETIMEDOUT|ECONNRESET)\b/.test(String(err))) throw err;
				await new Promise((r) => setTimeout(r, 250 * attempt));
			}
		}
	}

	async json<T>(method: 'GET' | 'POST' | 'PATCH' | 'DELETE', path: string, data?: unknown): Promise<T> {
		const res = await this.raw(method, path, data);
		if (!res.ok()) throw new Error(`${method} ${path}: HTTP ${res.status()} ${await res.text()}`);
		return (await res.json()) as T;
	}

	get<T>(path: string): Promise<T> {
		return this.json<T>('GET', path);
	}

	/** Adds a server pointing at the fake Jellyfin fixture's virtual server `key`. */
	addFakeServer(key: string, name = key): Promise<Server> {
		return this.json<Server>('POST', '/api/v1/servers', {
			name,
			provider: 'jellyfin',
			url: fakeServerUrl(key),
			api_key: env.fakeApiKey,
			enabled: true
		});
	}

	async roleId(name: string): Promise<number> {
		const { roles } = await this.get<{ roles: { id: number; name: string }[] }>('/api/v1/roles');
		const role = roles.find((r) => r.name === name);
		if (!role) throw new Error(`no role ${name}`);
		return role.id;
	}

	/** Creates an account. serverScope null = every server; a list limits the account to those servers. */
	async createAccount(username: string, password: string, role: string, serverScope: number[] | null = null): Promise<number> {
		const { id } = await this.json<{ id: number }>('POST', '/api/v1/accounts', {
			username,
			password,
			role_id: await this.roleId(role),
			server_scope: serverScope
		});
		return id;
	}

	/** Plays recorded in history for one server, newest first. */
	async history(serverId: number) {
		return this.get<{ total: number; items: { id: number; title: string; series_title: string; outcome: string; play_method: string }[] }>(
			`/api/v1/history?server_id=${serverId}`
		);
	}

	/** Titles of the live sessions Waywatch currently reports for one server. */
	async liveTitles(serverId: number): Promise<string[]> {
		const res = await this.get<{ servers: { server_id: number; sessions: { item: { title: string } }[] }[] }>(
			'/api/v1/sessions'
		);
		const snap = res.servers.find((s) => s.server_id === serverId);
		return (snap?.sessions ?? []).map((s) => s.item.title).sort();
	}
}

export function fakeServerUrl(key: string): string {
	return `${env.fakeUrl}/srv/${key}`;
}
