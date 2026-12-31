// Known media servers (for filters and labels) plus the global server scope.

import { api } from './api.ts';
import { can } from './session.svelte.ts';
import { live } from './live.svelte.ts';
import type { ProviderKind, Server } from './types.ts';

export interface ServerOption {
	id: number;
	name: string;
	provider: ProviderKind;
	status: string;
	/** Limits set for this server; 0 = none. */
	maxStreams: number;
	maxVideoTranscodes: number;
}

class Directory {
	list = $state<Server[] | null>(null);
	loading = $state(false);
	error = $state('');

	async load(): Promise<void> {
		if (!can('servers.view')) return;
		this.loading = true;
		try {
			const res = await api.get<{ servers: Server[] }>('/api/v1/servers');
			this.list = res.servers;
			this.error = '';
		} catch (err) {
			this.error = err instanceof Error ? err.message : String(err);
		} finally {
			this.loading = false;
		}
	}

	/** Servers from the API when visible, else from live snapshots. */
	get options(): ServerOption[] {
		if (this.list) {
			return this.list.map((s) => ({
				id: s.id,
				name: s.name,
				provider: s.provider,
				status: live.snapshots[s.id]?.status ?? s.status,
				maxStreams: s.max_streams ?? 0,
				maxVideoTranscodes: s.max_video_transcodes ?? 0
			}));
		}
		return live.servers.map((s) => ({
			id: s.server_id,
			name: s.server_name,
			provider: s.provider,
			status: s.status,
			maxStreams: 0,
			maxVideoTranscodes: 0
		}));
	}

	name(id: number | null | undefined): string {
		if (id == null) return '';
		return this.options.find((o) => o.id === id)?.name ?? `Server ${id}`;
	}
}

export const directory = new Directory();

const SCOPE_KEY = 'waywatch.scope';

function loadScope(): number | null {
	try {
		const v = Number(localStorage.getItem(SCOPE_KEY));
		return Number.isInteger(v) && v > 0 ? v : null;
	} catch {
		return null;
	}
}

/** Global server filter shared by Overview, Activity, History and Analytics. */
export const scope = $state({
	serverId: typeof window === 'undefined' ? null : loadScope()
});

export function setScope(id: number | null): void {
	scope.serverId = id;
	try {
		if (id) localStorage.setItem(SCOPE_KEY, String(id));
		else localStorage.removeItem(SCOPE_KEY);
	} catch {
		/* ignore */
	}
}
