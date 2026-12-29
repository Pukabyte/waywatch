// Linked people, labels and groups, and server-side account management
// (docs/users.md). Pure helpers so they can be unit tested.

import type { HistoryRow, MediaUser, Principal, ProviderKind } from './types.ts';

export interface LabelRef {
	id: number;
	name: string;
	kind: LabelKind;
	color: string;
}

export type LabelKind = 'label' | 'group';

export interface Label extends LabelRef {
	description: string;
	/** Accounts carrying it, counted only on servers the caller can see. */
	members: number;
}

export interface PersonAccount {
	id: number;
	server_id: number;
	server_name: string;
	provider: ProviderKind;
	name: string;
	is_admin: boolean;
	is_disabled: boolean;
	/** Linked by Waywatch itself (same name on another server), not by an administrator. */
	auto_linked?: boolean;
	plays: number;
	watched_ms: number;
	last_activity_at: number | null;
	whmcs_client_id?: number | null;
}

/** A person; plays and watch time are combined over the accounts listed. */
export interface Person {
	id: number;
	name: string;
	notes: string;
	created_at: number;
	accounts: PersonAccount[];
	plays: number;
	watched_ms: number;
	last_activity_at: number | null;
}

export interface Suggestion {
	reason: string;
	person_id: number | null;
	person_name?: string;
	accounts: {
		id: number;
		server_id: number;
		server_name: string;
		provider: ProviderKind;
		name: string;
		person_id: number | null;
	}[];
}

export interface UserEmail {
	user_id: number;
	address: string;
	/** Typed in Waywatch rather than read from the media server. */
	manual: boolean;
}

/** The client's page in WHMCS, or null without a client or a set-up WHMCS. */
export function whmcsHref(link: string, clientId: number | null | undefined): string | null {
	return link && clientId ? link.replaceAll('{id}', String(clientId)) : null;
}

/** Distinct WHMCS clients of a person's accounts, in account order. */
export function whmcsClients(accounts: readonly PersonAccount[]): number[] {
	return [...new Set(accounts.map((a) => a.whmcs_client_id).filter((c): c is number => Boolean(c)))];
}

/** A typed client ID: null when empty, undefined when it is not a valid number. */
export function parseClientId(s: string): number | null | undefined {
	const t = s.trim();
	if (!t) return null;
	return /^\d{1,12}$/.test(t) && Number(t) > 0 ? Number(t) : undefined;
}

export interface Management {
	available: boolean;
	reason?: string;
	note?: string;
}

export interface PeopleUser extends MediaUser {
	person_id: number | null;
	person_name: string | null;
	whmcs_client_id?: number | null;
	labels?: LabelRef[];
}

export interface PeopleUserList {
	total: number;
	items: PeopleUser[];
}

export interface PeopleUserProfile {
	user: PeopleUser;
	stats: {
		plays: number;
		watched_ms: number;
		transcode_pct: number | null;
		est_bytes: number | null;
		completed: number;
		/** Attempts too short to count as a play. */
		short_plays: number;
	};
	devices: { name: string; client: string; plays: number }[];
	clients: { label: string; plays: number }[];
	recent: HistoryRow[];
	person: Person | null;
	management: Management;
	/** At most one, and only for callers who manage users. */
	emails: UserEmail[];
	/** A client's page in WHMCS with {id} for the client ID; empty when not set up. */
	whmcs_link: string;
}

/**
 * Changing people, labels and groups needs users.manage and an account that
 * is not limited to specific servers (they span every server). The backend
 * enforces the same rule.
 */
export function managesPeople(p: Principal | null): boolean {
	if (!p || p.mfa_pending || p.server_scope) return false;
	return p.permissions.includes('*') || p.permissions.includes('users.manage');
}

/** Enabling or disabling an account on its server needs users.manage only. */
export function managesServerAccounts(p: Principal | null): boolean {
	if (!p || p.mfa_pending) return false;
	return p.permissions.includes('*') || p.permissions.includes('users.manage');
}

/** Colours offered for labels; the API accepts only #rrggbb or none. */
export const LABEL_COLORS = ['', '#2563eb', '#16a34a', '#d97706', '#dc2626', '#9333ea', '#0891b2', '#db2777', '#64748b'] as const;

export const COLOR_NAMES: Record<string, string> = {
	'': 'No colour',
	'#2563eb': 'Blue',
	'#16a34a': 'Green',
	'#d97706': 'Amber',
	'#dc2626': 'Red',
	'#9333ea': 'Purple',
	'#0891b2': 'Cyan',
	'#db2777': 'Pink',
	'#64748b': 'Slate'
};

/** Splits labels into groups and free labels, each sorted by name. */
export function splitLabels<T extends LabelRef>(labels: readonly T[]): { groups: T[]; labels: T[] } {
	const by = (a: T, b: T) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' });
	return {
		groups: labels.filter((l) => l.kind === 'group').sort(by),
		labels: labels.filter((l) => l.kind !== 'group').sort(by)
	};
}

/**
 * The label ids after choosing a group (null = no group): a user is in at
 * most one group, so any other group is dropped.
 */
export function withGroup(selected: readonly number[], all: readonly LabelRef[], group: number | null): number[] {
	const groupIds = new Set(all.filter((l) => l.kind === 'group').map((l) => l.id));
	const kept = selected.filter((id) => !groupIds.has(id));
	return group === null ? kept : [group, ...kept];
}

/** The label ids after ticking or unticking a free label. */
export function toggleLabel(selected: readonly number[], id: number, on: boolean): number[] {
	const rest = selected.filter((x) => x !== id);
	return on ? [...rest, id] : rest;
}

/** Validates a person or label name the way the API does. */
export function nameError(name: string): string {
	const n = name.trim();
	if (!n) return 'Enter a name.';
	if ([...n].length > 100) return 'Use at most 100 characters.';
	return '';
}

/** "Combined across 3 linked accounts" (or the scoped equivalent). */
export function combinedCaption(accounts: number): string {
	return accounts === 1 ? 'One linked account' : `Combined across ${accounts} linked accounts`;
}

/** Account ids a suggestion would link when confirmed (not yet linked). */
export function suggestionTargets(s: Suggestion): number[] {
	return s.accounts.filter((a) => a.person_id === null).map((a) => a.id);
}

/** Groups a page of users by person: people first (by name), then unlinked accounts. */
export function groupByPerson<T extends PeopleUser>(users: readonly T[]): { person: { id: number; name: string } | null; users: T[] }[] {
	const map = new Map<number, { person: { id: number; name: string }; users: T[] }>();
	const loose: T[] = [];
	for (const u of users) {
		if (u.person_id === null) {
			loose.push(u);
			continue;
		}
		let g = map.get(u.person_id);
		if (!g) {
			g = { person: { id: u.person_id, name: u.person_name ?? `Person ${u.person_id}` }, users: [] };
			map.set(u.person_id, g);
		}
		g.users.push(u);
	}
	const out: { person: { id: number; name: string } | null; users: T[] }[] = [...map.values()].sort((a, b) =>
		a.person.name.localeCompare(b.person.name, undefined, { sensitivity: 'base' })
	);
	if (loose.length) out.push({ person: null, users: loose });
	return out;
}

/** One row of the users list: a person with its accounts, or an unlinked account. */
export interface DirectoryEntry {
	kind: 'person' | 'account';
	person_id: number | null;
	name: string;
	accounts: PersonAccount[];
	plays: number;
	watched_ms: number;
	last_activity_at: number | null;
}

export interface DirectoryList {
	total: number;
	items: DirectoryEntry[];
}

export interface CountStat {
	label: string;
	plays: number;
	watched_ms: number;
}

/** A person's combined activity (GET /api/v1/people/{id}/profile). */
export interface PersonProfile {
	profile: {
		person: Person;
		totals: {
			plays: number;
			watched_ms: number;
			completed: number;
			transcode_pct: number | null;
			first_play_at: number | null;
			last_play_at: number | null;
		};
		servers: {
			server_id: number;
			server_name: string;
			provider: ProviderKind;
			accounts: number;
			plays: number;
			watched_ms: number;
			last_activity_at: number | null;
		}[];
		devices: { name: string; client: string; plays: number; watched_ms: number; last_at: number }[];
		clients: CountStat[];
		types: CountStat[];
		genres: CountStat[];
		/** Plays that could be matched to a catalogued item with genres. */
		genre_plays: number;
	};
	recent: HistoryRow[];
	emails: UserEmail[];
	whmcs_link: string;
}

/** Where a users-list row leads: the person page, or the account page for an unlinked account. */
export function entryHref(e: DirectoryEntry): `users/person/${number}` | `users/${number}` {
	return e.kind === 'person' && e.person_id !== null ? `users/person/${e.person_id}` : `users/${e.accounts[0]?.id ?? 0}`;
}

/** Distinct servers of an entry's accounts, in order, for the platform badges. */
export function entryPlatforms(e: DirectoryEntry): { provider: ProviderKind; server_name: string }[] {
	const seen = new Set<number>();
	const out: { provider: ProviderKind; server_name: string }[] = [];
	for (const a of e.accounts) {
		if (seen.has(a.server_id)) continue;
		seen.add(a.server_id);
		out.push({ provider: a.provider, server_name: a.server_name });
	}
	return out;
}

/** Share of plays whose genre is known, as a whole percent, or null with no plays. */
export function genreCoverage(genrePlays: number, plays: number): number | null {
	return plays > 0 ? Math.round((genrePlays / plays) * 100) : null;
}

/** Sort choices of the users lists on phones, which have no column headers. */
export const USER_SORTS = [
	['activity_desc', 'Recently active'],
	['activity_asc', 'Least recently active'],
	['plays_desc', 'Most plays'],
	['plays_asc', 'Fewest plays'],
	['watched_desc', 'Most watch time'],
	['watched_asc', 'Least watch time'],
	['name_asc', 'Name, A to Z']
] as const;

/** An address an account or person played from; a network when masked. */
export interface SeenAddress {
	address: string;
	/** Only when geolocation is on and knows the address. */
	place?: string;
	plays: number;
	first_seen: number;
	last_seen: number;
	/** The device of the most recent play. */
	device?: string;
	devices: number;
}

/** An account's use of an address (`/users/shared-addresses`). */
export interface AddressUse {
	id: number;
	server_id: number;
	server_name: string;
	name: string;
	person_id: number | null;
	person_name?: string;
	is_disabled: boolean;
	account_since: number;
	plays: number;
	first_seen: number;
	last_seen: number;
}

export interface SharedAddress {
	/** An IPv4 address or an IPv6 /64 network. */
	address: string;
	place?: string;
	people: number;
	last_seen: number;
	/** Used by both a disabled and an enabled account. */
	mixed: boolean;
	/** The first accounts; `account_count` is how many there are. */
	accounts: AddressUse[];
	account_count: number;
}

/** Someone else's account that used the same addresses. */
export interface Neighbour extends AddressUse {
	addresses: number;
}

export interface SharedAddresses<T = SharedAddress> {
	available: boolean;
	total: number;
	items: T[];
}

export interface SeenAddresses {
	/** False when the caller may not see addresses. */
	available: boolean;
	total: number;
	items: SeenAddress[];
}

/** The part of an account name worth searching people for: "kkwok" of "kkwok-trial-3068". */
export function nameHint(name: string): string {
	return /\p{L}{3,}/u.exec(name)?.[0] ?? '';
}

/** Accounts as one entry per name (ignoring case), with the servers it is used on. */
export function userNames(users: readonly Pick<MediaUser, 'id' | 'name' | 'server_name'>[]): { id: number; label: string; detail: string }[] {
	const byName = new Map<string, { id: number; label: string; detail: string }>();
	for (const u of users) {
		const key = u.name.toLowerCase();
		const seen = byName.get(key);
		if (seen) seen.detail += `, ${u.server_name}`;
		else byName.set(key, { id: u.id, label: u.name, detail: u.server_name });
	}
	return [...byName.values()];
}

/** Adds a name on its own line to a text list, unless it is in it already. */
export function addName(list: string, name: string): string {
	const names = list.split(/[\n,]/).map((s) => s.trim());
	if (names.some((n) => n.toLowerCase() === name.trim().toLowerCase())) return list;
	return [list.trimEnd(), name.trim()].filter(Boolean).join('\n');
}
