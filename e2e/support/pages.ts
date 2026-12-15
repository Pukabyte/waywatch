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
	{ path: '/libraries', heading: 'Libraries' },
	{ path: '/devices', heading: 'Devices' },
	{ path: '/servers', heading: 'Servers' },
	{ path: '/notifications?tab=rules', heading: 'Notifications' },
	{ path: '/notifications?tab=channels', heading: 'Notifications' },
	{ path: '/notifications?tab=log', heading: 'Notifications' },
	{ path: '/notifications?tab=inbox', heading: 'Notifications' },
	{ path: '/settings?tab=account', heading: 'Settings' },
	{ path: '/settings?tab=tokens', heading: 'Settings' },
	{ path: '/settings?tab=accounts', heading: 'Settings' },
	{ path: '/settings?tab=audit', heading: 'Settings' },
	{ path: '/settings?tab=backups', heading: 'Settings' },
	{ path: '/settings?tab=appearance', heading: 'Settings' },
	{ path: '/settings?tab=about', heading: 'Settings' }
];

/** Pages whose address depends on seeded data. */
export function dataPages(s: Showcase): AppPage[] {
	return [
		{ path: `/users/${s.userId}`, heading: s.userName },
		{ path: `/history?play=${s.playId}`, heading: 'History' }
	];
}
