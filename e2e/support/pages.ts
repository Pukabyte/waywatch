// Every page of the signed-in app, with the heading that shows it has rendered.

import type { Showcase } from './plays.ts';

export interface AppPage {
	path: string;
	heading: string;
}

export const STATIC_PAGES: AppPage[] = [
	{ path: '/', heading: 'Overview' },
	{ path: '/activity', heading: 'Live Activity' },
	{ path: '/history', heading: 'History' },
	{ path: '/analytics', heading: 'Analytics' },
	{ path: '/users', heading: 'Users' },
	{ path: '/users/people', heading: 'People' },
	{ path: '/users/labels', heading: 'Labels and groups' },
	{ path: '/users/shared', heading: 'Shared addresses' },
	{ path: '/libraries', heading: 'Libraries' },
	{ path: '/libraries?tab=overview', heading: 'Libraries' },
	{ path: '/libraries?tab=watching', heading: 'Libraries' },
	{ path: '/libraries?tab=formats', heading: 'Libraries' },
	{ path: '/libraries?tab=items', heading: 'Libraries' },
	{ path: '/libraries?tab=changes', heading: 'Libraries' },
	{ path: '/libraries?tab=duplicates', heading: 'Libraries' },
	{ path: '/devices', heading: 'Devices' },
	{ path: '/servers', heading: 'Servers' },
	{ path: '/history/import', heading: 'Import history' },
	{ path: '/reports', heading: 'Reports' },
	{ path: '/diagnostics?tab=playback', heading: 'Diagnostics' },
	{ path: '/diagnostics?tab=endpoints', heading: 'Diagnostics' },
	{ path: '/diagnostics?tab=compare', heading: 'Diagnostics' },
	{ path: '/incidents?tab=incidents', heading: 'Incidents' },
	{ path: '/incidents?tab=uptime', heading: 'Incidents' },
	{ path: '/incidents?tab=maintenance', heading: 'Incidents' },
	{ path: '/rules?tab=rules', heading: 'Rules' },
	{ path: '/rules?tab=log', heading: 'Rules' },
	{ path: '/rules/api-requests', heading: 'API request alerts' },
	{ path: '/integrations', heading: 'Integrations' },
	{ path: '/infrastructure?tab=agents', heading: 'Infrastructure' },
	{ path: '/infrastructure?tab=probes', heading: 'Infrastructure' },
	{ path: '/notifications?tab=rules', heading: 'Notifications' },
	{ path: '/notifications?tab=channels', heading: 'Notifications' },
	{ path: '/notifications?tab=log', heading: 'Notifications' },
	{ path: '/notifications?tab=inbox', heading: 'Notifications' },
	{ path: '/settings?tab=account', heading: 'Settings' },
	{ path: '/settings?tab=tokens', heading: 'Settings' },
	{ path: '/settings?tab=accounts', heading: 'Settings' },
	{ path: '/settings?tab=audit', heading: 'Settings' },
	{ path: '/settings?tab=backups', heading: 'Settings' },
	{ path: '/settings?tab=privacy', heading: 'Settings' },
	{ path: '/settings?tab=metrics', heading: 'Settings' },
	{ path: '/settings?tab=enforcement', heading: 'Settings' },
	{ path: '/settings?tab=status-page', heading: 'Settings' },
	{ path: '/settings?tab=appearance', heading: 'Settings' },
	{ path: '/settings?tab=about', heading: 'Settings' },
	{ path: '/api-docs', heading: 'API reference' }
];

/** Pages whose address depends on seeded data. */
export function dataPages(s: Showcase): AppPage[] {
	return [
		{ path: `/users/${s.userId}`, heading: s.userName },
		{ path: `/servers/${s.server.id}`, heading: s.server.name },
		{ path: `/servers/${s.server.id}?tab=activity`, heading: s.server.name },
		{ path: `/history?play=${s.playId}`, heading: 'History' }
	];
}
