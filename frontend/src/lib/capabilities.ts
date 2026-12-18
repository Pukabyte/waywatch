import type { Capabilities, Capability, Support } from './types.ts';

export const CAPABILITY_ORDER: Capability[] = [
	'sessions',
	'realtime_events',
	'transcode_details',
	'hw_accel_info',
	'transcode_speed',
	'remote_address',
	'stop_playback',
	'send_message',
	'users',
	'user_management',
	'devices',
	'libraries',
	'library_counts',
	'recently_added',
	'library_items',
	'images',
	'scheduled_tasks',
	'activity_log',
	'history_import',
	'client_buffering'
];

export const CAPABILITY_LABELS: Record<Capability, string> = {
	sessions: 'Active sessions',
	realtime_events: 'Real-time events',
	transcode_details: 'Transcode details',
	hw_accel_info: 'Hardware acceleration info',
	transcode_speed: 'Transcode speed',
	remote_address: 'Client IP address',
	stop_playback: 'Stop playback',
	send_message: 'Send message',
	users: 'Users',
	user_management: 'Enable/disable users',
	devices: 'Devices',
	libraries: 'Libraries',
	library_counts: 'Library item counts',
	recently_added: 'Recently added',
	library_items: 'Library items',
	images: 'Artwork',
	scheduled_tasks: 'Scheduled tasks',
	activity_log: 'Activity log',
	history_import: 'History import',
	client_buffering: 'Client buffering'
};

export const SUPPORT_LABELS: Record<Support, string> = {
	native: 'Native',
	plugin: 'Plugin',
	plugin_missing: 'Plugin missing',
	agent: 'Needs agent',
	unavailable: 'Unavailable',
	unknown: 'Unknown'
};

export function isAvailable(s: Support | undefined): boolean {
	return s === 'native' || s === 'plugin';
}

export function hasCap(caps: Capabilities | null | undefined, c: Capability): boolean {
	return isAvailable(caps?.[c]?.support);
}
