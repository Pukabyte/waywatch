// Widget type to component. Kept apart from the registry (widgets.ts) so the
// registry stays free of Svelte and can be unit tested.

import type { Component } from 'svelte';
import type { WidgetProps, WidgetType } from '../../dashboard/layout.ts';
import ActiveStreams from './widgets/ActiveStreams.svelte';
import AgentHosts from './widgets/AgentHosts.svelte';
import Bandwidth from './widgets/Bandwidth.svelte';
import Inbox from './widgets/Inbox.svelte';
import Integrations from './widgets/Integrations.svelte';
import LiveEvents from './widgets/LiveEvents.svelte';
import MethodShare from './widgets/MethodShare.svelte';
import NowPlaying from './widgets/NowPlaying.svelte';
import OpenIncidents from './widgets/OpenIncidents.svelte';
import PlaybackMethods from './widgets/PlaybackMethods.svelte';
import PlaysTrend from './widgets/PlaysTrend.svelte';
import RecentPlays from './widgets/RecentPlays.svelte';
import ServerStatus from './widgets/ServerStatus.svelte';
import StreamSlots from './widgets/StreamSlots.svelte';
import TopMedia from './widgets/TopMedia.svelte';
import TopUsers from './widgets/TopUsers.svelte';
import UniqueViewers from './widgets/UniqueViewers.svelte';
import Uptime from './widgets/Uptime.svelte';

export const WIDGET_COMPONENTS: Record<WidgetType, Component<WidgetProps>> = {
	'active-streams': ActiveStreams,
	'unique-viewers': UniqueViewers,
	'playback-methods': PlaybackMethods,
	bandwidth: Bandwidth,
	'now-playing': NowPlaying,
	'stream-slots': StreamSlots,
	'live-events': LiveEvents,
	'server-status': ServerStatus,
	'recent-plays': RecentPlays,
	'plays-trend': PlaysTrend,
	'top-media': TopMedia,
	'top-users': TopUsers,
	'method-share': MethodShare,
	'open-incidents': OpenIncidents,
	uptime: Uptime,
	'agent-hosts': AgentHosts,
	integrations: Integrations,
	inbox: Inbox
};
