// First-run checklist on the Overview: pure helpers (steps, provider hints,
// remembered state). The component is components/GettingStarted.svelte.

import type { ProviderKind } from './types.ts';

export interface ProviderHint {
	provider: ProviderKind;
	label: string;
	/** What to enter as the server address. */
	url: string;
	/** What to enter as the key or token. */
	key: string;
	/** The History → Import source that fits this provider best. */
	importHint: string;
}

export const PROVIDER_HINTS: ProviderHint[] = [
	{
		provider: 'jellyfin',
		label: 'Jellyfin',
		url: 'Usually http://host:8096.',
		key: 'An API key: Dashboard → API Keys.',
		importHint: 'Media server (needs the Playback Reporting plugin) or a Jellystat backup.'
	},
	{
		provider: 'emby',
		label: 'Emby',
		url: 'Usually http://host:8096.',
		key: 'An API key: Server settings → Advanced → API Keys.',
		importHint: 'Media server (needs the Playback Reporting plugin).'
	},
	{
		provider: 'plex',
		label: 'Plex',
		url: 'Usually http://host:32400.',
		key: 'The server owner’s X-Plex-Token.',
		importHint: 'Media server (approximate) or Tautulli history for full records.'
	},
	{
		provider: 'silo',
		label: 'Silo',
		url: 'The address you open Silo with.',
		key: 'An API key with the admin:monitor:read scope.',
		importHint: 'Media server (reads Silo’s playback history).'
	}
];

export type StepId = 'server' | 'import' | 'notify';

export interface Step {
	id: StepId;
	title: string;
	done: boolean;
}

export interface Access {
	manageServers: boolean;
	importHistory: boolean;
	manageNotifications: boolean;
}

/** State read from the API. Anything not true (unknown, unreadable) leaves the step unticked. */
export interface Detected {
	imported?: boolean;
	hasChannel?: boolean;
}

/** The steps this account can act on, in order. Steps it lacks permission for are left out. */
export function buildSteps(hasServer: boolean, access: Access, detected: Detected = {}): Step[] {
	const steps: Step[] = [];
	if (access.manageServers) steps.push({ id: 'server', title: 'Add your first media server', done: hasServer });
	if (access.importHistory) steps.push({ id: 'import', title: 'Import your existing watch history', done: detected.imported === true });
	if (access.manageNotifications) steps.push({ id: 'notify', title: 'Set up a notification channel', done: detected.hasChannel === true });
	return steps;
}

/**
 * The History → Import source (its kind id) that fits a provider best. Jellyfin
 * and Emby read the Playback Reporting plugin, Plex its view history and Silo
 * its own history; all of them are the "media server" source.
 */
export function recommendedImportSource(provider: ProviderKind | undefined): string | null {
	switch (provider) {
		case 'jellyfin':
		case 'emby':
		case 'plex':
		case 'silo':
			return 'server_pull';
		default:
			return null;
	}
}

/** The ?source= value to preselect, or null when it is not one of the known source ids. */
export function preselectedSource(param: string | null, known: readonly string[]): string | null {
	return param && known.includes(param) ? param : null;
}

export interface Remembered {
	/** The checklist was used; keep it after the first server exists. */
	started: boolean;
	dismissed: boolean;
}

export const STORAGE_KEY = 'waywatch.onboarding';

export function parseRemembered(raw: string | null): Remembered {
	try {
		const v = JSON.parse(raw ?? '{}');
		return { started: v?.started === true, dismissed: v?.dismissed === true };
	} catch {
		return { started: false, dismissed: false };
	}
}

/**
 * Whether to show the checklist. With no server it shows until dismissed; once
 * servers exist it only stays for an account that began the checklist.
 */
export function shouldShow(serverCount: number | null, r: Remembered, steps: Step[]): boolean {
	if (serverCount === null || r.dismissed || steps.length === 0) return false;
	if (serverCount === 0) return true;
	return r.started && steps.some((s) => !s.done);
}
