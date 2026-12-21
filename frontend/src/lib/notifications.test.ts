import { describe, expect, it } from 'vitest';
import {
	buildChannelInput,
	buildRuleInput,
	buildTemplate,
	channelFormFrom,
	channelToggleInput,
	formatSeconds,
	insertAt,
	newChannelForm,
	newRuleForm,
	reasonLabel,
	ruleFormFrom,
	ruleToggleInput,
	splitList,
	statusLabel,
	timeZoneOptions,
	type Channel,
	type ChannelKindInfo,
	type Rule,
	type TriggerInfo
} from './notifications.ts';

const webhook: ChannelKindInfo = {
	kind: 'webhook',
	name: 'Generic webhook',
	available: true,
	fields: [
		{ key: 'url', type: 'string', required: true, secret: true, description: '' },
		{ key: 'header_name', type: 'string', required: false, secret: false, description: '' },
		{ key: 'header_value', type: 'string', required: false, secret: true, description: '' },
		{ key: 'signing_secret', type: 'string', required: false, secret: true, description: '' }
	]
};

const gotify: ChannelKindInfo = {
	kind: 'gotify',
	name: 'Gotify',
	available: true,
	fields: [
		{ key: 'server_url', type: 'string', required: true, secret: false, description: '' },
		{ key: 'token', type: 'string', required: true, secret: true, description: '' },
		{ key: 'priority', type: 'int', required: false, secret: false, default: 5, description: '' },
		{ key: 'markdown', type: 'bool', required: false, secret: false, description: '' }
	]
};

const ntfyTags: ChannelKindInfo = {
	kind: 'ntfy',
	name: 'ntfy',
	available: true,
	fields: [{ key: 'tags', type: 'string_list', required: false, secret: false, description: '' }]
};

const storedWebhook: Channel = {
	id: 7,
	name: 'Hook',
	kind: 'webhook',
	enabled: true,
	config: { header_name: 'Authorization' },
	has_secret: true,
	secret_fields: ['header_value', 'signing_secret', 'url'],
	quiet_hours: { enabled: true, start: '22:00', end: '07:00', timezone: 'Europe/Berlin' },
	created_at: 1,
	updated_at: 2
};

describe('buildChannelInput', () => {
	it('creates a channel with defaults, typed secrets and no clear list', () => {
		const form = newChannelForm(gotify, 'Europe/Berlin');
		expect(form.values.priority).toBe('5');
		expect(form.quiet.timezone).toBe('Europe/Berlin');
		form.values.server_url = ' http://gotify.lan ';
		form.secrets.token = ' abc ';
		const { input, errors } = buildChannelInput(form, gotify);
		expect(errors).toEqual({});
		expect(input).toEqual({
			name: 'Gotify',
			kind: 'gotify',
			enabled: true,
			config: { server_url: 'http://gotify.lan', priority: 5, markdown: false },
			secret: { token: 'abc' },
			clear_secrets: [],
			quiet_hours: { enabled: false }
		});
	});

	it('requires required secrets on create', () => {
		const form = newChannelForm(gotify, 'UTC');
		form.values.server_url = 'http://x';
		expect(buildChannelInput(form, gotify).errors.token).toBe('Required.');
	});

	it('keeps stored secrets when left blank on edit', () => {
		const form = channelFormFrom(storedWebhook, webhook, 'UTC');
		expect(form.values.header_name).toBe('Authorization');
		const { input, errors } = buildChannelInput(form, webhook, storedWebhook);
		expect(errors).toEqual({});
		expect(input.secret).toEqual({});
		expect(input.clear_secrets).toEqual([]);
		expect(input.quiet_hours).toEqual({ enabled: true, start: '22:00', end: '07:00', timezone: 'Europe/Berlin' });
	});

	it('sends clear_secrets only for stored secrets and lets a new value win', () => {
		const form = channelFormFrom(storedWebhook, webhook, 'UTC');
		form.clear.signing_secret = true;
		form.clear.header_value = true;
		form.secrets.header_value = 'Bearer new';
		const { input, errors } = buildChannelInput(form, webhook, storedWebhook);
		expect(errors).toEqual({});
		expect(input.clear_secrets).toEqual(['signing_secret']);
		expect(input.secret).toEqual({ header_value: 'Bearer new' });
	});

	it('ignores clearing a secret that is not stored', () => {
		const ch = { ...storedWebhook, secret_fields: ['url'] };
		const form = channelFormFrom(ch, webhook, 'UTC');
		form.clear.signing_secret = true;
		expect(buildChannelInput(form, webhook, ch).input.clear_secrets).toEqual([]);
	});

	it('rejects clearing a required secret without a replacement', () => {
		const form = channelFormFrom(storedWebhook, webhook, 'UTC');
		form.clear.url = true;
		expect(buildChannelInput(form, webhook, storedWebhook).errors.url).toBe('Required.');
		form.secrets.url = 'http://127.0.0.1:9/x';
		const r = buildChannelInput(form, webhook, storedWebhook);
		expect(r.errors.url).toBeUndefined();
		expect(r.input.clear_secrets).toEqual([]);
		expect(r.input.secret.url).toBe('http://127.0.0.1:9/x');
	});

	it('validates numbers, lists and quiet hours', () => {
		const form = newChannelForm(gotify, 'UTC');
		form.values.server_url = 'http://x';
		form.secrets.token = 't';
		form.values.priority = 'high';
		form.quiet.enabled = true;
		form.quiet.start = '07:00';
		form.quiet.end = '07:00';
		const r = buildChannelInput(form, gotify);
		expect(r.errors.priority).toBe('Enter a whole number.');
		expect(r.errors.quiet).toBe('Start and end must differ.');

		const tags = newChannelForm(ntfyTags, 'UTC');
		tags.values.tags = 'warning, tv\n  skull ';
		expect(buildChannelInput(tags, ntfyTags).input.config).toEqual({ tags: ['warning', 'tv', 'skull'] });
		tags.values.tags = '';
		expect(buildChannelInput(tags, ntfyTags).input.config).toEqual({});
	});

	it('builds a toggle payload that keeps secrets and settings', () => {
		expect(channelToggleInput(storedWebhook, false)).toEqual({
			name: 'Hook',
			kind: 'webhook',
			enabled: false,
			config: { header_name: 'Authorization' },
			secret: {},
			clear_secrets: [],
			quiet_hours: storedWebhook.quiet_hours
		});
	});
});

const playStarted: TriggerInfo = {
	id: 'play_started',
	name: 'Playback started',
	description: '',
	severity: 'info',
	available: true,
	fields: [],
	conditions: ['users', 'exclude_users', 'item_types', 'methods', 'clients'],
	default_cooldown_seconds: 0,
	supports_escalation: false,
	dedup_key: 'server + user'
};

const offline: TriggerInfo = {
	...playStarted,
	id: 'server_offline',
	conditions: [],
	default_cooldown_seconds: 300,
	supports_escalation: true
};

const bandwidth: TriggerInfo = { ...playStarted, id: 'bandwidth_exceeded', conditions: ['min_mbps'] };

describe('buildRuleInput', () => {
	it('sends the video downscale limits only for triggers that take them', () => {
		const transcodes: TriggerInfo = {
			...playStarted,
			id: 'excessive_transcoding',
			conditions: ['min_transcodes', 'min_source_height', 'max_output_height']
		};
		const f = newRuleForm('excessive_transcoding');
		f.name = '4K down to 1080p';
		f.channelIds = [1];
		f.minSourceHeight = '2000';
		f.maxOutputHeight = '1080';
		const ok = buildRuleInput(f, transcodes, false);
		expect(ok.errors).toEqual({});
		expect(ok.input?.conditions).toEqual({ min_source_height: 2000, max_output_height: 1080 });
		expect(buildRuleInput(f, bandwidth, false).input?.conditions).toEqual({});
		f.maxOutputHeight = 'tall';
		expect(buildRuleInput(f, transcodes, false).errors.max_output_height).toBeTruthy();
	});

	it('sends only the trigger’s conditions and null servers for all', () => {
		const f = newRuleForm('play_started');
		f.name = ' Plays ';
		f.channelIds = [2];
		f.users = 'alice, bob';
		f.methods = ['transcode'];
		f.minMbps = '20'; // not a play_started condition
		f.outcomes = ['completed']; // not a play_started condition
		f.escalate = true; // not supported
		const { input, errors } = buildRuleInput(f, playStarted, false);
		expect(errors).toEqual({});
		expect(input).toEqual({
			name: 'Plays',
			trigger: 'play_started',
			enabled: true,
			server_ids: null,
			channel_ids: [2],
			conditions: { users: ['alice', 'bob'], methods: ['transcode'] },
			template: {},
			cooldown_seconds: null,
			bypass_quiet_hours: false,
			escalation: null
		});
	});

	it('requires servers, channels and an available trigger', () => {
		const f = newRuleForm('buffering');
		f.allServers = false;
		const { errors } = buildRuleInput(f, { ...playStarted, id: 'buffering', available: false }, false);
		expect(Object.keys(errors).sort()).toEqual(['channels', 'name', 'servers', 'trigger']);
	});

	it('builds escalation, cooldown and server lists', () => {
		const f = newRuleForm('server_offline');
		f.name = 'Down';
		f.channelIds = [1];
		f.allServers = false;
		f.serverIds = [3, 4];
		f.cooldown = '600';
		f.escalate = true;
		f.escalateAfter = '30';
		f.escalateChannelIds = [5];
		f.bypassQuiet = true;
		const { input, errors } = buildRuleInput(f, offline, false);
		expect(errors).toEqual({});
		expect(input.server_ids).toEqual([3, 4]);
		expect(input.cooldown_seconds).toBe(600);
		expect(input.escalation).toEqual({ after_minutes: 30, channel_ids: [5] });
		expect(input.bypass_quiet_hours).toBe(true);

		f.escalateChannelIds = [];
		f.cooldown = '-1';
		const bad = buildRuleInput(f, offline, false).errors;
		expect(bad.escalateChannels).toBeDefined();
		expect(bad.cooldown).toBeDefined();
	});

	it('requires min_mbps for bandwidth rules', () => {
		const f = newRuleForm('bandwidth_exceeded');
		f.name = 'BW';
		f.channelIds = [1];
		expect(buildRuleInput(f, bandwidth, false).errors.min_mbps).toBeDefined();
		f.minMbps = '12.5';
		const r = buildRuleInput(f, bandwidth, false);
		expect(r.errors).toEqual({});
		expect(r.input.conditions).toEqual({ min_mbps: 12.5 });
	});

	it('builds CDN conditions with defaults and requires a limit or a percentage', () => {
		const cdn: TriggerInfo = {
			...playStarted,
			id: 'cdn_degraded',
			conditions: ['cdn_metric', 'cdn_limit', 'cdn_slower_percent', 'consecutive_runs', 'hold_minutes']
		};
		const f = newRuleForm('cdn_degraded');
		f.name = 'CDN';
		f.channelIds = [1];
		let r = buildRuleInput(f, cdn, false);
		expect(r.errors).toEqual({});
		expect(r.input.conditions).toEqual({ cdn_metric: 'throughput', cdn_slower_percent: 25, consecutive_runs: 3 });
		f.cdnMetric = 'ttfb';
		f.cdnLimit = '400';
		f.cdnSlowerPercent = '';
		f.consecutiveRuns = '5';
		r = buildRuleInput(f, cdn, false);
		expect(r.input.conditions).toEqual({ cdn_metric: 'ttfb', cdn_limit: 400, consecutive_runs: 5 });
		expect(ruleFormFrom({ ...r.input, id: 1, created_at: 0, updated_at: 0 } as unknown as Rule).cdnLimit).toBe('400');
		f.cdnLimit = '';
		f.consecutiveRuns = '50';
		r = buildRuleInput(f, cdn, false);
		expect(Object.keys(r.errors).sort()).toEqual(['cdn_limit', 'consecutive_runs']);
		// Not sent for other triggers.
		expect(buildRuleInput({ ...f, trigger: 'play_started' }, playStarted, false).input.conditions).toEqual({});
	});

	it('builds infrastructure conditions and round-trips them', () => {
		const disk: TriggerInfo = {
			...playStarted,
			id: 'low_disk',
			infrastructure: true,
			conditions: ['threshold_percent', 'min_free_gib', 'hold_minutes', 'agents', 'mounts']
		};
		const f = newRuleForm('low_disk');
		f.name = 'Disk';
		f.channelIds = [1];
		f.thresholdPercent = '';
		f.minFreeGib = '25.5';
		f.holdMinutes = '10';
		f.agentIds = [4];
		f.mounts = '/srv\nC:';
		f.checkIds = [9]; // not a disk condition
		f.users = 'alice'; // not a disk condition
		const r = buildRuleInput(f, disk, false);
		expect(r.errors).toEqual({});
		expect(r.input.conditions).toEqual({ min_free_gib: 25.5, hold_minutes: 10, agents: [4], mounts: ['/srv', 'C:'] });
		const back = ruleFormFrom({ ...r.input, id: 1, created_at: 0, updated_at: 0, cooldown_seconds: 21600 });
		expect(back.minFreeGib).toBe('25.5');
		expect(back.agentIds).toEqual([4]);
		expect(back.mounts).toBe('/srv\nC:');

		f.thresholdPercent = '120';
		f.holdMinutes = '2000';
		const bad = buildRuleInput(f, disk, false).errors;
		expect(bad.threshold_percent).toBeDefined();
		expect(bad.hold_minutes).toBeDefined();
	});

	it('builds temperature, network and container conditions', () => {
		const base = { ...playStarted, infrastructure: true };
		const temp: TriggerInfo = { ...base, id: 'high_temperature', conditions: ['threshold_celsius', 'hysteresis', 'hold_minutes', 'agents', 'temp_sources', 'sensors'] };
		const f = newRuleForm('high_temperature');
		f.name = 'Hot';
		f.channelIds = [1];
		f.thresholdCelsius = '80';
		f.hysteresis = '5';
		f.tempSources = ['gpu'];
		f.sensors = 'coretemp Package id 0\nGPU 0';
		f.interfaces = 'eth0'; // not a temperature condition
		let r = buildRuleInput(f, temp, false);
		expect(r.errors).toEqual({});
		expect(r.input.conditions).toEqual({ threshold_celsius: 80, hysteresis: 5, temp_sources: ['gpu'], sensors: ['coretemp Package id 0', 'GPU 0'] });
		const back = ruleFormFrom({ ...r.input, id: 1, created_at: 0, updated_at: 0, cooldown_seconds: 1800 });
		expect(back.thresholdCelsius).toBe('80');
		expect(back.hysteresis).toBe('5');
		expect(back.tempSources).toEqual(['gpu']);
		f.thresholdCelsius = '200';
		f.hysteresis = '-1';
		const bad = buildRuleInput(f, temp, false).errors;
		expect(bad.threshold_celsius).toBeDefined();
		expect(bad.hysteresis).toBeDefined();

		const net: TriggerInfo = { ...base, id: 'network_errors', conditions: ['min_errors_per_minute', 'directions', 'interfaces', 'hysteresis', 'hold_minutes', 'agents'] };
		const g = newRuleForm('network_errors');
		g.name = 'Errors';
		g.channelIds = [1];
		g.directions = ['rx'];
		g.interfaces = 'eth0, eno1';
		r = buildRuleInput(g, net, false);
		expect(r.errors).toEqual({});
		expect(r.input.conditions).toEqual({ directions: ['rx'], interfaces: ['eth0', 'eno1'] });
		g.minErrorsPerMinute = '0.5';
		expect(buildRuleInput(g, net, false).input.conditions.min_errors_per_minute).toBe(0.5);

		const mem: TriggerInfo = { ...base, id: 'container_memory', conditions: ['threshold_mib', 'containers', 'hysteresis', 'hold_minutes', 'agents'] };
		const m = newRuleForm('container_memory');
		m.name = 'Mem';
		m.channelIds = [1];
		m.containers = 'abc123';
		expect(buildRuleInput(m, mem, false).errors.threshold_mib).toBeDefined();
		m.thresholdMib = '512';
		r = buildRuleInput(m, mem, false);
		expect(r.errors).toEqual({});
		expect(r.input.conditions).toEqual({ threshold_mib: 512, containers: ['abc123'] });
	});

	it('allows container CPU above 100 % but not host CPU', () => {
		const cpu: TriggerInfo = { ...playStarted, id: 'container_cpu', infrastructure: true, conditions: ['threshold_percent', 'containers', 'hysteresis', 'hold_minutes', 'agents'] };
		const f = newRuleForm('container_cpu');
		f.name = 'CPU';
		f.channelIds = [1];
		f.thresholdPercent = '250';
		const r = buildRuleInput(f, cpu, false);
		expect(r.errors).toEqual({});
		expect(r.input.conditions).toEqual({ threshold_percent: 250 });
		f.thresholdPercent = '20000';
		expect(buildRuleInput(f, cpu, false).errors.threshold_percent).toBeDefined();
		const host = { ...cpu, id: 'high_cpu' };
		f.thresholdPercent = '250';
		expect(buildRuleInput(f, host, false).errors.threshold_percent).toBeDefined();
	});

	it('sends probe statuses and checks for probe failure rules', () => {
		const probe: TriggerInfo = { ...playStarted, id: 'probe_failure', infrastructure: true, conditions: ['hold_minutes', 'checks', 'probe_statuses'] };
		const f = newRuleForm('probe_failure');
		f.name = 'Probe';
		f.channelIds = [1];
		f.checkIds = [2, 3];
		f.probeStatuses = ['down'];
		f.thresholdPercent = '50'; // not a probe condition
		const r = buildRuleInput(f, probe, false);
		expect(r.errors).toEqual({});
		expect(r.input.conditions).toEqual({ checks: [2, 3], probe_statuses: ['down'] });
	});

	it('includes Discord settings only when a Discord channel is used', () => {
		const f = newRuleForm('play_started');
		f.title = '{{.User}}';
		f.discordMode = 'both';
		f.discordContent = 'hi {{.User}}';
		f.embedColorOn = true;
		f.embedColor = '#ff0000';
		f.embedFields = [
			{ name: 'User', value: '{{.User}}', inline: true },
			{ name: ' ', value: '', inline: false }
		];
		expect(buildTemplate(f, false)).toEqual({ title: '{{.User}}' });
		expect(buildTemplate(f, true)).toEqual({
			title: '{{.User}}',
			discord: {
				mode: 'both',
				content: 'hi {{.User}}',
				embed: { color: '#ff0000', fields: [{ name: 'User', value: '{{.User}}', inline: true }] }
			}
		});
		f.discordMode = 'text';
		expect(buildTemplate(f, true).discord).toEqual({ mode: 'text', content: 'hi {{.User}}' });
		f.discordMode = '';
		expect(buildTemplate(f, true).discord?.content).toBeUndefined();
	});

	it('round-trips a stored rule through the form', () => {
		const rule: Rule = {
			id: 1,
			name: 'Down',
			trigger: 'server_offline',
			enabled: true,
			server_ids: [2],
			channel_ids: [1],
			conditions: {},
			template: {
				title: 'T',
				discord: { mode: 'embed', embed: { color: '#00FF00', fields: [{ name: 'a', value: 'b' }] } }
			},
			cooldown_seconds: 300,
			bypass_quiet_hours: true,
			escalation: { after_minutes: 20, channel_ids: [9] },
			created_at: 0,
			updated_at: 0
		};
		const form = ruleFormFrom(rule);
		const { input, errors } = buildRuleInput(form, offline, true);
		expect(errors).toEqual({});
		expect(input).toEqual({
			name: 'Down',
			trigger: 'server_offline',
			enabled: true,
			server_ids: [2],
			channel_ids: [1],
			conditions: {},
			template: {
				title: 'T',
				discord: { mode: 'embed', embed: { color: '#00ff00', fields: [{ name: 'a', value: 'b', inline: false }] } }
			},
			cooldown_seconds: 300,
			bypass_quiet_hours: true,
			escalation: { after_minutes: 20, channel_ids: [9] }
		});
		expect(ruleToggleInput(rule, false)).toMatchObject({ enabled: false, escalation: rule.escalation, server_ids: [2] });
	});
});

describe('helpers', () => {
	it('splits lists', () => {
		expect(splitList(' a, b\n\nc ,')).toEqual(['a', 'b', 'c']);
	});
	it('inserts at the caret', () => {
		expect(insertAt('Hello world', 6, 6, '{{.User}} ')).toEqual({ value: 'Hello {{.User}} world', caret: 16 });
		expect(insertAt('abc', 1, 2, 'X')).toEqual({ value: 'aXc', caret: 2 });
		expect(insertAt('abc', 99, 99, '!')).toEqual({ value: 'abc!', caret: 4 });
	});
	it('labels statuses and reasons', () => {
		expect(statusLabel('suppressed')).toBe('Suppressed');
		expect(reasonLabel('quiet_hours')).toMatch(/Quiet hours/);
		expect(reasonLabel('')).toBe('');
		expect(reasonLabel('something_new')).toBe('something_new');
	});
	it('formats seconds', () => {
		expect(formatSeconds(0)).toBe('none');
		expect(formatSeconds(300)).toBe('5 min');
		expect(formatSeconds(86400)).toBe('1 d');
		expect(formatSeconds(5430)).toBe('1 h 30 min 30 s');
	});
	it('lists time zones with UTC first and extras included', () => {
		const z = timeZoneOptions(['Mars/Olympus']);
		expect(z[0]).toBe('UTC');
		expect(z).toContain('Mars/Olympus');
	});
});
