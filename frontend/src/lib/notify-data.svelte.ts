// Shared state for the Notifications page: trigger and channel-kind catalogs,
// channels and rules. Loaded once per visit and refreshed after changes.

import { api } from './api.ts';
import { Async } from './async.svelte.ts';
import { can, session } from './session.svelte.ts';
import type {
	Channel,
	ChannelKindInfo,
	InfraTarget,
	Rule,
	TemplateField,
	TriggerInfo,
	TriggersResponse
} from './notifications.ts';

export interface ManageState {
	allowed: boolean;
	/** Why management is unavailable, for a short explanation. */
	reason: string;
}

/** Rules and channels are global: server-scoped accounts may not change them. */
export function manageState(): ManageState {
	if (!can('notifications.manage')) {
		return { allowed: false, reason: 'You can view notification settings. Changing them requires the notifications.manage permission.' };
	}
	if (session.principal?.server_scope != null) {
		return {
			allowed: false,
			reason: 'Your account is restricted to specific servers, so it cannot change notification rules or channels, which apply to every server.'
		};
	}
	return { allowed: true, reason: '' };
}

class NotifyData {
	triggers = new Async<TriggersResponse>();
	kinds = new Async<ChannelKindInfo[]>();
	channels = new Async<Channel[]>();
	rules = new Async<Rule[]>();

	loadCatalogs(): void {
		if (!this.triggers.data) {
			void this.triggers.run((signal) => api.get<TriggersResponse>('/api/v1/notifications/triggers', { signal }));
		}
		if (!this.kinds.data) {
			void this.kinds.run((signal) =>
				api
					.get<{ channel_kinds: ChannelKindInfo[] }>('/api/v1/notifications/channel-kinds', { signal })
					.then((r) => r.channel_kinds ?? [])
			);
		}
	}

	loadChannels(): Promise<void> {
		return this.channels.run(
			(signal) =>
				api.get<{ channels: Channel[] }>('/api/v1/notifications/channels', { signal }).then((r) => r.channels ?? []),
			{ keep: true }
		);
	}

	loadRules(): Promise<void> {
		return this.rules.run(
			(signal) => api.get<{ rules: Rule[] }>('/api/v1/notifications/rules', { signal }).then((r) => r.rules ?? []),
			{ keep: true }
		);
	}

	get triggerList(): TriggerInfo[] {
		return this.triggers.data?.triggers ?? [];
	}

	/** Agents infrastructure rules can be limited to (empty without permission). */
	get agents(): InfraTarget[] {
		return this.triggers.data?.agents ?? [];
	}

	/** Probe checks infrastructure rules can be limited to. */
	get checks(): InfraTarget[] {
		return this.triggers.data?.checks ?? [];
	}

	get functions(): TemplateField[] {
		return this.triggers.data?.template_functions ?? [];
	}

	trigger(id: string): TriggerInfo | null {
		return this.triggerList.find((t) => t.id === id) ?? null;
	}

	triggerName(id: string): string {
		if (id === 'test') return 'Test message';
		if (id === 'scheduled_report') return 'Scheduled report';
		return this.trigger(id)?.name ?? id;
	}

	kind(kind: string): ChannelKindInfo | null {
		return (this.kinds.data ?? []).find((k) => k.kind === kind) ?? null;
	}

	kindName(kind: string): string {
		return this.kind(kind)?.name ?? kind;
	}

	channel(id: number): Channel | null {
		return (this.channels.data ?? []).find((c) => c.id === id) ?? null;
	}

	channelName(id: number): string {
		return this.channel(id)?.name ?? `Channel ${id}`;
	}

	ruleName(id: number | null): string {
		if (id == null) return '';
		return (this.rules.data ?? []).find((r) => r.id === id)?.name ?? `Rule ${id}`;
	}
}

export const notifyData = new NotifyData();
