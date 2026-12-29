// Searches behind SearchPicker fields.

import { api } from './api.ts';
import type { PickResult } from './components/SearchPicker.svelte';
import { nameHint, userNames, type PeopleUserList, type Person } from './people.ts';

const LIMIT = 10;

async function people(q: string, signal: AbortSignal): Promise<PickResult> {
	const r = await api.get<{ total: number; items: Person[] }>('/api/v1/people', { query: { q, limit: LIMIT }, signal });
	return {
		items: r.items.map((p) => ({
			id: p.id,
			label: p.name,
			detail: p.accounts.map((a) => `${a.name} on ${a.server_name}`).join(', ') || 'No accounts yet'
		})),
		more: r.total > r.items.length
	};
}

/** Finds people; before anything is typed, those with a name like account's. */
export function searchPeople(account: string) {
	return async (q: string, signal: AbortSignal): Promise<PickResult> => {
		const hint = q ? '' : nameHint(account);
		if (hint) {
			const similar = await people(hint, signal);
			if (similar.items.length) return { ...similar, note: `Names like “${hint}”. Type to search everyone.` };
		}
		return people(q, signal);
	};
}

/** Finds media accounts, on one server when serverId is set. */
export function searchUsers(serverId: string) {
	return async (q: string, signal: AbortSignal): Promise<PickResult> => {
		const r = await api.get<PeopleUserList>('/api/v1/users', { query: { q, server_id: serverId, sort: 'match', limit: LIMIT }, signal });
		return { items: r.items.map((u) => ({ id: u.id, label: u.name, detail: u.server_name })), more: r.total > r.items.length };
	};
}

/** Finds user names, each once with the servers it is used on. */
export async function searchUserNames(q: string, signal: AbortSignal): Promise<PickResult> {
	const r = await api.get<PeopleUserList>('/api/v1/users', { query: { q, sort: 'match', limit: 30 }, signal });
	const names = userNames(r.items);
	return { items: names.slice(0, LIMIT), more: names.length > LIMIT || r.total > r.items.length };
}

/** Finds users of a server that an import can be mapped to. */
export function searchImportTargets(serverId: number) {
	return async (q: string, signal: AbortSignal): Promise<PickResult> => {
		const r = await api.get<{ items: { id: number; name: string }[] }>(`/api/v1/imports/targets/${serverId}/users`, { query: { q }, signal });
		return { items: r.items.slice(0, LIMIT).map((u) => ({ id: u.id, label: u.name })), more: r.items.length > LIMIT };
	};
}
