import { describe, expect, it } from 'vitest';
import {
	actionAvailability,
	buildRuleInput,
	changeCondition,
	conditionSummary,
	newRuleForm,
	ruleFormFrom,
	ruleFormFromTemplate,
	ruleMode,
	ruleToggleInput,
	type AutomatedRule,
	type ConditionDef,
	type ServerSupport
} from './rules.ts';

const streams: ConditionDef = {
	id: 'concurrent_streams',
	name: 'Too many concurrent streams',
	description: '',
	category: 'playback',
	available: true,
	subject: 'user',
	params: [
		{ key: 'max_streams', label: 'Maximum streams', type: 'int', description: '', min: 1, max: 100, default: 2, unit: 'streams' },
		{ key: 'include_paused', label: 'Count paused sessions', type: 'bool', description: '', default: true },
		{ key: 'across_linked', label: 'Combine linked accounts', type: 'bool', description: '', default: false }
	],
	filters: ['server_ids', 'users', 'clients', 'devices', 'libraries', 'item_types'],
	exceptions: ['users', 'devices', 'clients', 'ip_ranges'],
	actions: ['notify', 'message', 'stop'],
	supports_hold: true,
	observation: false,
	replay: 'plays',
	default_cooldown_seconds: 600
};

const offline: ConditionDef = {
	...streams,
	id: 'server_offline',
	name: 'Server offline for too long',
	params: [{ key: 'offline_minutes', label: 'Offline for at least', type: 'int', description: '', min: 1, max: 10080, default: 10 }],
	filters: ['server_ids'],
	exceptions: [],
	actions: ['notify'],
	supports_hold: false,
	default_cooldown_seconds: 3600
};

const addresses: ConditionDef = { ...streams, id: 'concurrent_addresses', name: 'Addresses', observation: true, actions: ['notify'] };

const servers: ServerSupport[] = [
	{ id: 1, name: 'Home', provider: 'jellyfin', message: true, stop: true },
	{ id: 2, name: 'Cabin', provider: 'emby', message: true, stop: false, stop_reason: 'Emby does not support stopping streams' }
];

describe('new rules are safe by default', () => {
	it('starts in dry-run without enforcement and with condition defaults', () => {
		const f = newRuleForm(streams);
		expect(f.dryRun).toBe(true);
		expect(f.enforce).toBe(false);
		expect(f.message).toBe(false);
		expect(f.stop).toBe(false);
		expect(f.params).toEqual({ max_streams: '2', include_paused: true, across_linked: false });
		expect(f.cooldownMinutes).toBe('10');
	});

	it('builds a dry-run body even with a stop action chosen', () => {
		const f = { ...newRuleForm(streams), name: 'Limit', notify: false, stop: true };
		const { input, errors } = buildRuleInput(f, streams);
		expect(errors).toEqual({});
		expect(input.dry_run).toBe(true);
		expect(input.enforce).toBe(false);
		expect(input.actions).toEqual([{ kind: 'stop', text: undefined }]);
	});
});

describe('buildRuleInput', () => {
	it('sends agent filters only for infrastructure conditions', () => {
		const cpu: ConditionDef = {
			...offline,
			id: 'host_cpu',
			name: 'Host CPU utilization',
			category: 'infrastructure',
			params: [{ key: 'max_percent', label: 'CPU at or above', type: 'float', description: '', min: 1, max: 100, default: 90, unit: '%' }],
			filters: ['server_ids', 'agent_ids'],
			supports_hold: true,
			replay: ''
		};
		const f = { ...newRuleForm(cpu), name: 'CPU', channelIds: [1], agentIds: [3, 5], checkIds: [7], holdMinutes: '5' };
		const { input, errors } = buildRuleInput(f, cpu);
		expect(errors).toEqual({});
		expect(input.params).toEqual({ max_percent: 90 });
		expect(input.filters.agent_ids).toEqual([3, 5]);
		expect(input.filters.check_ids).toBeUndefined();
		expect(input.hold_seconds).toBe(300);
		const back = ruleFormFrom({ ...input, id: 1, created_at: 0, updated_at: 0 } as unknown as AutomatedRule, cpu);
		expect(back.agentIds).toEqual([3, 5]);
		const playback = buildRuleInput({ ...newRuleForm(streams), name: 'x', channelIds: [1], agentIds: [3] }, streams);
		expect(playback.input.filters.agent_ids).toBeUndefined();
	});

	it('converts params, filters, exceptions and minutes', () => {
		const f = {
			...newRuleForm(streams),
			name: ' Limit ',
			params: { max_streams: '3', include_paused: false, across_linked: true },
			allServers: false,
			serverIds: [1],
			users: 'alice, bob\ncarol',
			exIpRanges: '192.168.0.0/16\n10.0.0.1',
			channelIds: [4],
			holdMinutes: '0.5',
			cooldownMinutes: '30'
		};
		const { input, errors } = buildRuleInput(f, streams);
		expect(errors).toEqual({});
		expect(input.name).toBe('Limit');
		expect(input.params).toEqual({ max_streams: 3, include_paused: false, across_linked: true });
		expect(input.filters).toEqual({ server_ids: [1], users: ['alice', 'bob', 'carol'], clients: undefined, devices: undefined, libraries: undefined, item_types: undefined });
		expect(input.exceptions.ip_ranges).toEqual(['192.168.0.0/16', '10.0.0.1']);
		expect(input.hold_seconds).toBe(30);
		expect(input.cooldown_seconds).toBe(1800);
		expect(input.actions).toEqual([{ kind: 'notify', channel_ids: [4], bypass_quiet_hours: undefined }]);
	});

	it('reports field errors', () => {
		const f = {
			...newRuleForm(streams),
			params: { max_streams: '1.5', include_paused: true, across_linked: false },
			allServers: false,
			message: true,
			exIpRanges: 'not-an-ip',
			holdMinutes: '-1'
		};
		const { errors } = buildRuleInput(f, streams);
		expect(Object.keys(errors).sort()).toEqual(['channels', 'exIpRanges', 'hold', 'messageText', 'name', 'param.max_streams', 'servers']);
	});

	it('requires an action and refuses enforcement without an enforcement action', () => {
		const f = { ...newRuleForm(streams), name: 'x', notify: false, enforce: true };
		expect(Object.keys(buildRuleInput(f, streams).errors).sort()).toEqual(['actions', 'enforce']);
	});

	it('drops filters and hold that do not apply to the condition', () => {
		const f = { ...newRuleForm(offline), name: 'Down', users: 'alice', holdMinutes: '5', channelIds: [1] };
		const { input, errors } = buildRuleInput(f, offline);
		expect(errors).toEqual({});
		expect(input.filters).toEqual({ server_ids: null });
		expect(input.hold_seconds).toBe(0);
	});
});

describe('round trip and condition changes', () => {
	const rule: AutomatedRule = {
		id: 3,
		name: 'Limit',
		description: 'd',
		enabled: false,
		condition: 'concurrent_streams',
		params: { max_streams: 4, include_paused: false, across_linked: true },
		filters: { server_ids: [2], clients: ['Web'] },
		exceptions: { users: ['admin'] },
		actions: [
			{ kind: 'notify', channel_ids: [1, 2], bypass_quiet_hours: true },
			{ kind: 'message', header: 'Hi', text: 'Too many' },
			{ kind: 'stop', text: 'Bye' }
		],
		hold_seconds: 90,
		cooldown_seconds: 600,
		dry_run: false,
		enforce: true,
		enforce_account_id: 1,
		enforce_account: 'admin',
		created_at: 0,
		updated_at: 0
	};

	it('restores every field', () => {
		const f = ruleFormFrom(rule, streams);
		expect(f.params).toEqual({ max_streams: '4', include_paused: false, across_linked: true });
		expect(f.holdMinutes).toBe('1.5');
		const { input, errors } = buildRuleInput(f, streams);
		expect(errors).toEqual({});
		expect(input.actions).toEqual(rule.actions);
		expect(input.enforce).toBe(true);
		expect(input.dry_run).toBe(false);
		expect(input.filters.server_ids).toEqual([2]);
		expect(input.exceptions.users).toEqual(['admin']);
	});

	it('toggle keeps everything but enabled', () => {
		const t = ruleToggleInput(rule, true);
		expect(t.enabled).toBe(true);
		expect(t.actions).toBe(rule.actions);
		expect(t.enforce).toBe(true);
	});

	it('changing to a notify-only condition clears enforcement', () => {
		const f = changeCondition(ruleFormFrom(rule, streams), offline);
		expect(f.message || f.stop || f.enforce).toBe(false);
		expect(f.params).toEqual({ offline_minutes: '10' });
		expect(f.holdMinutes).toBe('0');
	});

	it('summarizes the condition', () => {
		expect(conditionSummary(rule, streams)).toBe('Too many concurrent streams: maximum streams 4');
	});
});

describe('actionAvailability', () => {
	it('never offers enforcement for observations', () => {
		const a = actionAvailability('stop', addresses, servers, null);
		expect(a.allowed).toBe(false);
		expect(a.reason).toMatch(/observation/);
	});

	it('explains when the condition has no such action', () => {
		expect(actionAvailability('stop', offline, servers, null)).toMatchObject({ allowed: false });
		expect(actionAvailability('notify', offline, servers, null).allowed).toBe(true);
	});

	it('disables provider actions no selected server supports, with the reason', () => {
		const a = actionAvailability('stop', streams, servers, [2]);
		expect(a.allowed).toBe(false);
		expect(a.reason).toBe('Cabin: Emby does not support stopping streams.');
	});

	it('allows partially supported actions and lists the gaps', () => {
		const a = actionAvailability('stop', streams, servers, null);
		expect(a.allowed).toBe(true);
		expect(a.unsupported).toEqual([{ name: 'Cabin', reason: 'Emby does not support stopping streams' }]);
		expect(actionAvailability('message', streams, servers, null).unsupported).toEqual([]);
	});

	it('explains when no server is visible', () => {
		expect(actionAvailability('stop', streams, [], null)).toMatchObject({ allowed: false, reason: 'No enabled server is visible to your account.' });
	});
});

describe('ruleMode', () => {
	const base = { enabled: true, dry_run: false, enforce: true, actions: [{ kind: 'stop' as const }] };
	it('describes each state', () => {
		expect(ruleMode({ ...base, enabled: false }, null).label).toBe('Off');
		expect(ruleMode({ ...base, dry_run: true }, null).label).toBe('Dry run');
		expect(ruleMode({ ...base, enforce: false }, null).label).toBe('Live');
		expect(ruleMode(base, { allow_messages: true, allow_stops: false }).label).toBe('Live, enforcement off globally');
		expect(ruleMode(base, { allow_messages: false, allow_stops: true }).label).toBe('Live, enforcing');
	});
});

describe('ruleFormFromTemplate', () => {
	it('fills the form but keeps dry run on, enforcement off and no channels', () => {
		const form = ruleFormFromTemplate(
			{
				id: 'concurrent-streams',
				name: 'Limit concurrent streams per user',
				category: 'playback',
				description: 'Notifies when a user has too many streams.',
				rule: {
					name: 'Limit concurrent streams per user',
					condition: 'concurrent_streams',
					params: { max_streams: 3, include_paused: true },
					hold_seconds: 120,
					cooldown_seconds: 1800,
					exceptions: { users: ['admin'] },
					actions: [{ kind: 'notify' }]
				}
			},
			streams
		);
		expect(form.name).toBe('Limit concurrent streams per user');
		expect(form.params.max_streams).toBe('3');
		expect(form.holdMinutes).toBe('2');
		expect(form.cooldownMinutes).toBe('30');
		expect(form.exUsers).toBe('admin');
		expect(form.notify).toBe(true);
		expect(form.channelIds).toEqual([]);
		expect(form.message || form.stop || form.enforce).toBe(false);
		expect(form.dryRun).toBe(true);
		expect(form.allServers).toBe(true);
	});
});
