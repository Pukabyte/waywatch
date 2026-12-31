// What each dashboard widget is called, what it needs and how it starts out.
// Sizes and accepted settings come from the shared catalog (layout.ts).

import type { Permission } from '../types.ts';
import { CATALOG, type Size, type WidgetItem, type WidgetSettings, type WidgetType } from './layout.ts';

export type WidgetGroup = 'live' | 'stats' | 'ops';

export const GROUP_LABELS: Record<WidgetGroup, string> = {
	live: 'Live activity',
	stats: 'History and statistics',
	ops: 'Operations'
};

export interface WidgetMeta {
	title: string;
	description: string;
	group: WidgetGroup;
	/** Every one of these is required; without them the widget is hidden. */
	perms: Permission[];
	/** Size of a newly added widget. */
	size: Size;
	/** Settings applied when a setting is absent. */
	defaults: WidgetSettings;
}

export const WIDGETS: Record<WidgetType, WidgetMeta> = {
	'active-streams': {
		title: 'Active streams',
		description: 'How many streams are playing right now.',
		group: 'live',
		perms: ['activity.view'],
		size: 's',
		defaults: {}
	},
	'unique-viewers': {
		title: 'Unique viewers',
		description: 'How many different people are watching right now.',
		group: 'live',
		perms: ['activity.view'],
		size: 's',
		defaults: {}
	},
	'playback-methods': {
		title: 'Playback methods',
		description: 'Current streams split into direct play, direct stream and transcode.',
		group: 'live',
		perms: ['activity.view'],
		size: 's',
		defaults: {}
	},
	bandwidth: {
		title: 'Bandwidth',
		description: 'Total bitrate of the current streams, from what the servers report.',
		group: 'live',
		perms: ['activity.view'],
		size: 's',
		defaults: {}
	},
	'now-playing': {
		title: 'Playing now',
		description: 'The current streams with their progress and playback method.',
		group: 'live',
		perms: ['activity.view'],
		size: 'm',
		defaults: { limit: 6 }
	},
	'stream-slots': {
		title: 'Stream slots',
		description: 'How many streams and video transcodes each server runs, against the limits set for it, and what is playing there.',
		group: 'live',
		perms: ['activity.view', 'servers.view'],
		size: 'l',
		defaults: { limit: 5 }
	},
	'live-events': {
		title: 'Playback events',
		description: 'Plays starting, pausing and stopping, as they happen while this page is open.',
		group: 'live',
		perms: ['activity.view'],
		size: 's',
		defaults: { limit: 8 }
	},
	'server-status': {
		title: 'Server status',
		description: 'Which media servers are online, and why the others are not.',
		group: 'live',
		perms: ['servers.view'],
		size: 's',
		defaults: {}
	},
	'recent-plays': {
		title: 'Recently watched',
		description: 'The latest finished plays.',
		group: 'stats',
		perms: ['history.view'],
		size: 'm',
		defaults: { limit: 8 }
	},
	'plays-trend': {
		title: 'Plays per day',
		description: 'Plays or watch time per day, split by playback method.',
		group: 'stats',
		perms: ['stats.view'],
		size: 'm',
		defaults: { range: '30d', metric: 'plays' }
	},
	'top-media': {
		title: 'Top media',
		description: 'The top movies or shows by watch time, plays or viewers.',
		group: 'stats',
		perms: ['stats.view'],
		size: 's',
		defaults: { kind: 'movie', rank: 'watch_time', range: '7d', limit: 5 }
	},
	'top-users': {
		title: 'Top users',
		description: 'Who watched the most.',
		group: 'stats',
		perms: ['stats.view'],
		size: 's',
		defaults: { range: '30d', limit: 5 }
	},
	'method-share': {
		title: 'Transcode vs direct',
		description: 'The share of plays that were direct play, direct stream or transcoded.',
		group: 'stats',
		perms: ['stats.view'],
		size: 's',
		defaults: { range: '30d' }
	},
	'open-incidents': {
		title: 'Open incidents',
		description: 'Incidents that are still open, most recent first.',
		group: 'ops',
		perms: ['incidents.view'],
		size: 'm',
		defaults: { limit: 5 }
	},
	uptime: {
		title: 'Uptime',
		description: 'Availability of each server as measured from the Waywatch host.',
		group: 'ops',
		perms: ['incidents.view'],
		size: 'm',
		defaults: { window: '30d' }
	},
	'agent-hosts': {
		title: 'Monitored hosts',
		description: 'CPU, memory, disk and GPU use reported by monitoring agents.',
		group: 'ops',
		perms: ['infrastructure.manage'],
		size: 's',
		defaults: {}
	},
	integrations: {
		title: 'Integrations',
		description: 'Health of the connected external services.',
		group: 'ops',
		perms: ['integrations.view'],
		size: 's',
		defaults: {}
	},
	inbox: {
		title: 'Notifications',
		description: 'Your newest in-app notifications.',
		group: 'ops',
		perms: ['notifications.view'],
		size: 's',
		defaults: { show: 'all', limit: 5 }
	}
};

/** Whether the viewer may see a widget type. */
export function permitted(type: WidgetType, can: (p: Permission) => boolean): boolean {
	return WIDGETS[type].perms.every(can);
}

/** A widget's settings with defaults filled in. */
export function settingsOf(w: WidgetItem): WidgetSettings {
	return { ...WIDGETS[w.type].defaults, ...(w.settings ?? {}) };
}

export const SETTING_LABELS: Record<string, { label: string; options?: Record<string, string> }> = {
	server: { label: 'Server' },
	range: { label: 'Period', options: { '7d': 'Last 7 days', '30d': 'Last 30 days', '90d': 'Last 90 days' } },
	window: {
		label: 'Period',
		options: { '24h': 'Last 24 hours', '7d': 'Last 7 days', '30d': 'Last 30 days', '90d': 'Last 90 days' }
	},
	metric: { label: 'Show', options: { plays: 'Plays', watch_time: 'Watch time' } },
	rank: { label: 'Rank by', options: { watch_time: 'Watch time', plays: 'Plays', viewers: 'Viewers' } },
	kind: { label: 'Media', options: { movie: 'Movies', show: 'Shows' } },
	limit: { label: 'Rows' },
	show: { label: 'Show', options: { all: 'All notifications', unread: 'Unread only' } }
};

/** Row counts offered for "limit" settings, within the catalog bounds. */
export const LIMIT_CHOICES = [3, 5, 6, 8, 10, 15, 20];

export const RANGE_DAYS: Record<string, number> = { '24h': 1, '7d': 7, '30d': 30, '90d': 90 };

/** The title shown on a placed widget; some depend on its settings. */
export function widgetTitle(w: WidgetItem): string {
	const s = settingsOf(w);
	switch (w.type) {
		case 'top-media':
			return s.kind === 'show' ? 'Top shows' : 'Top movies';
		case 'plays-trend':
			return s.metric === 'watch_time' ? 'Watch time per day' : 'Plays per day';
		default:
			return WIDGETS[w.type].title;
	}
}

/** Whether a widget has settings worth a settings dialog. */
export function hasSettings(type: WidgetType): boolean {
	return Object.keys(CATALOG.widgets[type].settings).length > 0;
}
