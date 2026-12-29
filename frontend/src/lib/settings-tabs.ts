import type { IconName } from './components/Icon.svelte';
import type { Permission } from './types.ts';

export type SettingsTabId =
	| 'account'
	| 'tokens'
	| 'accounts'
	| 'audit'
	| 'backups'
	| 'privacy'
	| 'metrics'
	| 'enforcement'
	| 'people'
	| 'status-page'
	| 'appearance'
	| 'about';

export interface SettingsTab {
	id: SettingsTabId;
	label: string;
	icon: IconName;
	perm?: Permission;
}

/** Sections of the Settings page, also offered by the quick search. */
export const SETTINGS_TABS: SettingsTab[] = [
	{ id: 'account', label: 'My account', icon: 'user' },
	{ id: 'tokens', label: 'API tokens', icon: 'key' },
	{ id: 'accounts', label: 'Accounts', icon: 'users', perm: 'accounts.manage' },
	{ id: 'audit', label: 'Audit log', icon: 'shield', perm: 'audit.view' },
	{ id: 'backups', label: 'Backups', icon: 'download', perm: 'settings.manage' },
	{ id: 'privacy', label: 'Privacy & data retention', icon: 'eye-off', perm: 'settings.manage' },
	{ id: 'metrics', label: 'Metrics', icon: 'chart', perm: 'settings.manage' },
	{ id: 'enforcement', label: 'Rule enforcement', icon: 'zap', perm: 'settings.manage' },
	{ id: 'people', label: 'People & contacts', icon: 'link', perm: 'users.manage' },
	{ id: 'status-page', label: 'Status page', icon: 'globe', perm: 'settings.manage' },
	{ id: 'appearance', label: 'Appearance', icon: 'sun' },
	{ id: 'about', label: 'About', icon: 'info' }
];
