// Matching behind the quick search dialog. Pure, so it can be unit tested.

import type { IconName } from './components/Icon.svelte';
import type { Item } from './library.ts';
import type { Person, PeopleUser } from './people.ts';

export interface Entry {
	/** Unique over all groups. */
	key: string;
	label: string;
	detail?: string;
	icon: IconName;
	href: string;
}

/** How closely a name matches: 0 all of it, 1 its start, 2 the start of a word, 3 inside, -1 not. */
function closeness(name: string, q: string): number {
	const n = name.toLowerCase();
	const i = n.indexOf(q);
	if (i < 0) return -1;
	if (n === q) return 0;
	if (i === 0) return 1;
	return /[^\p{L}\p{N}]$/u.test(n.slice(0, i)) || n.includes(` ${q}`) ? 2 : 3;
}

/** The entries whose label matches, closest first and otherwise in their own order. wordStart leaves out matches inside a word. */
export function closest<T extends { label: string }>(entries: readonly T[], text: string, limit: number, wordStart = false): T[] {
	const q = text.trim().toLowerCase();
	return entries
		.map((e) => ({ e, rank: closeness(e.label, q) }))
		.filter((x) => x.rank >= 0 && !(wordStart && x.rank === 3))
		.sort((a, b) => a.rank - b.rank)
		.slice(0, limit)
		.map((x) => x.e);
}

/** One entry per title, however many servers or copies hold it. */
export function titleEntries(items: readonly Item[], q: string, limit: number, href: (title: string) => string): Entry[] {
	const byTitle = new Map<string, { label: string; it: Item; servers: Set<string> }>();
	for (const it of items) {
		const key = `${it.type}:${it.title.toLowerCase()}:${it.year ?? ''}`;
		const seen = byTitle.get(key);
		if (seen) seen.servers.add(it.server_name);
		else byTitle.set(key, { label: it.title, it, servers: new Set([it.server_name]) });
	}
	return closest([...byTitle.values()], q, limit).map(({ it, servers }) => ({
		key: `title-${it.id}`,
		label: it.title,
		detail: [it.type === 'series' ? 'Show' : 'Movie', it.year, [...servers].join(', ')].filter(Boolean).join(' · '),
		icon: it.type === 'series' ? 'tv' : 'film',
		href: href(it.title)
	}));
}

/** People, then the accounts that belong to none of the people listed. */
export function userEntries(people: readonly Person[], users: readonly PeopleUser[], limit: number, base: string): Entry[] {
	const listed = new Set(people.flatMap((p) => p.accounts.map((a) => a.id)));
	return [
		...people.map((p) => ({
			key: `person-${p.id}`,
			label: p.name,
			detail: p.accounts.map((a) => `${a.name} on ${a.server_name}`).join(', ') || 'No accounts yet',
			icon: 'users' as const,
			href: `${base}/person/${p.id}`
		})),
		...users
			.filter((u) => !listed.has(u.id))
			.map((u) => ({ key: `user-${u.id}`, label: u.name, detail: u.server_name, icon: 'user' as const, href: `${base}/${u.id}` }))
	].slice(0, limit);
}
