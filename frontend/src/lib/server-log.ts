// Scheduled tasks, devices and activity log of a media server.

import type { IconName } from './components/Icon.svelte';
import type { Capability, Permission } from './types.ts';

export interface ServerTask {
	id: string;
	name: string;
	description?: string;
	category?: string;
	/** idle, running, cancelling, or '' when the server does not say. */
	state: string;
	progress?: number;
	schedule?: string;
	last_status?: string;
	last_error?: string;
	last_started?: string;
	last_ended?: string;
	next_run?: string;
}
export interface ServerTasks {
	tasks: ServerTask[];
	read_at: string;
}

export interface ServerDevice {
	id: string;
	name: string;
	client: string;
	app_version?: string;
	last_user_name?: string;
	last_activity?: string;
	media_user_id: number | null;
}
export interface ServerDevices {
	devices: ServerDevice[];
	/** All devices of the server; the list holds at most 5,000. */
	total: number;
	read_at: string;
}

export interface ServerLogEntry {
	id: string;
	time: string;
	severity: 'info' | 'warning' | 'error';
	type?: string;
	title: string;
	detail?: string;
	address?: string;
	media_user_id: number | null;
	user_name: string;
}
export interface ServerLogPage {
	entries: ServerLogEntry[];
	next_cursor: string;
	read_at: string;
}

/** Tasks by category, with what runs now and what failed first in each. */
export function taskGroups(tasks: ServerTask[]): { name: string; tasks: ServerTask[] }[] {
	const rank = (t: ServerTask) => (t.state === 'running' || t.state === 'cancelling' ? 0 : t.last_status === 'failed' ? 1 : 2);
	const by = new Map<string, ServerTask[]>();
	for (const t of tasks) {
		const name = t.category ? t.category[0].toUpperCase() + t.category.slice(1) : 'Other';
		by.set(name, [...(by.get(name) ?? []), t]);
	}
	return [...by]
		.map(([name, list]) => ({ name, tasks: list.sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name)) }))
		.sort((a, b) => rank(a.tasks[0]) - rank(b.tasks[0]) || a.name.localeCompare(b.name));
}

/** Adds a page. Entries written since the last page shift the offsets, so a page can repeat some. */
export function mergeEntries(have: ServerLogEntry[], more: ServerLogEntry[]): ServerLogEntry[] {
	const seen = new Set(have.map((e) => e.id));
	const out = [...have];
	for (const e of more) {
		if (!seen.has(e.id)) out.push(e);
		seen.add(e.id);
	}
	return out;
}

export interface ServerTab {
	id: 'tasks' | 'devices' | 'activity';
	label: string;
	icon: IconName;
	cap: Capability;
	perms: Permission[];
}

/** The sections of a server's page. */
export const SERVER_TABS: ServerTab[] = [
	{ id: 'tasks', label: 'Scheduled tasks', icon: 'calendar', cap: 'scheduled_tasks', perms: ['servers.view'] },
	{ id: 'devices', label: 'Devices', icon: 'devices', cap: 'devices', perms: ['servers.view', 'users.view'] },
	{ id: 'activity', label: 'Activity log', icon: 'report', cap: 'activity_log', perms: ['servers.view', 'users.view', 'diagnostics.run'] }
];

export const serverTabs = (can: (perm: Permission) => boolean): ServerTab[] => SERVER_TABS.filter((t) => t.perms.every((p) => can(p)));
