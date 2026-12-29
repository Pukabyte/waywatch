<script lang="ts">
	// Create or edit an automated rule: condition and thresholds, filters,
	// exceptions, actions, timing and mode, with a test panel that evaluates
	// the unsaved rule against current sessions or replays history.
	import { tick } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { humanize, providerLabel } from '../../format.ts';
	import { notifyData } from '../../notify-data.svelte.ts';
	import {
		actionAvailability,
		buildRuleInput,
		changeCondition,
		ITEM_TYPES,
		newRuleForm,
		ruleFormFrom,
		ruleFormFromTemplate,
		type ActionKind,
		type AutomatedRule,
		type Catalog,
		type ConditionDef,
		type InfraTarget,
		type RuleForm,
		type RuleTemplate,
		type TestResult
	} from '../../rules.ts';
	import { can } from '../../session.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import type { Library } from '../../types.ts';
	import Dialog from '../Dialog.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import AddUserField from '../people/AddUserField.svelte';
	import TestResults from './TestResults.svelte';

	interface Props {
		open: boolean;
		/** The rule to edit; null creates a new one. */
		rule: AutomatedRule | null;
		/** A preset to start a new rule from (ignored when editing). */
		template?: RuleTemplate | null;
		catalog: Catalog;
		onsaved?: () => void;
	}
	let { open = $bindable(), rule, template = null, catalog, onsaved }: Props = $props();

	const uid = `arule-${Math.random().toString(36).slice(2, 8)}`;
	let form = $state<RuleForm>(newRuleForm());
	let touched = $state(false);
	let busy = $state(false);
	let saveError = $state<{ message: string; hint: string } | null>(null);

	const conditions = $derived(catalog.conditions);
	const cond = $derived<ConditionDef | null>(conditions.find((c) => c.id === form.condition) ?? null);
	const built = $derived(buildRuleInput(form, cond));
	const errors = $derived(touched ? built.errors : {});
	const filters = $derived(new Set(cond?.filters ?? []));
	const exceptions = $derived(new Set(cond?.exceptions ?? []));
	const scopeIds = $derived(form.allServers ? null : form.serverIds);

	const canChannels = can('notifications.view');
	const channels = $derived(notifyData.channels.data ?? []);

	// Servers the rule may cover: those in the catalog plus any the rule
	// already names that are no longer listed (disabled or removed).
	const serverChoices = $derived([
		...catalog.servers.map((s) => ({ id: s.id, label: `${s.name} (${providerLabel(s.provider)})` })),
		...form.serverIds.filter((id) => !catalog.servers.some((s) => s.id === id)).map((id) => ({ id, label: `Server ${id} (disabled or removed)` }))
	]);

	// ------------------------------------------------ libraries (optional filter)
	let libraries = $state<Library[] | null>(null);
	let librariesError = $state('');
	async function loadLibraries() {
		if (libraries || !can('libraries.view')) return;
		try {
			libraries = (await api.get<{ items: Library[] }>('/api/v1/libraries')).items ?? [];
		} catch (err) {
			librariesError = errorText(err).message;
		}
	}

	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			const r = rule;
			const first = conditions.find((c) => c.available) ?? null;
			const tpl = r ? null : template;
			form = r
				? ruleFormFrom(r, conditions.find((c) => c.id === r.condition) ?? null)
				: tpl
					? ruleFormFromTemplate(tpl, conditions.find((c) => c.id === tpl.rule.condition) ?? null)
					: newRuleForm(first);
			testMode = 'now';
			touched = false;
			saveError = null;
			testResult = null;
			testError = null;
			if (canChannels) void notifyData.loadChannels();
			void loadLibraries();
		}
		wasOpen = open;
	});

	function chooseCondition(c: ConditionDef) {
		if (!c.available) return;
		form = changeCondition(form, c);
		testResult = null;
		if (!c.replay) testMode = 'now';
	}

	function toggleId(list: number[], id: number, on: boolean): number[] {
		return on ? (list.includes(id) ? list : [...list, id]) : list.filter((x) => x !== id);
	}
	function toggleStr(list: string[], v: string, on: boolean): string[] {
		return on ? (list.includes(v) ? list : [...list, v]) : list.filter((x) => x !== v);
	}

	// ------------------------------------------------ actions
	const avail = $derived({
		notify: actionAvailability('notify', cond, catalog.servers, scopeIds),
		message: actionAvailability('message', cond, catalog.servers, scopeIds),
		stop: actionAvailability('stop', cond, catalog.servers, scopeIds)
	});
	const wantsEnforcement = $derived(form.message || form.stop);
	const missingPerms = $derived(
		[
			form.message && !can('streams.message') ? 'streams.message' : '',
			form.stop && !can('streams.terminate') ? 'streams.terminate' : ''
		].filter((p) => p !== '')
	);
	const globalOff = $derived(
		[
			form.message && !catalog.settings.allow_messages ? 'messaging viewers' : '',
			form.stop && !catalog.settings.allow_stops ? 'stopping streams' : ''
		].filter((p) => p !== '')
	);

	function setAction(kind: ActionKind, on: boolean) {
		if (kind === 'notify') form.notify = on;
		else if (kind === 'message') form.message = on;
		else form.stop = on;
		if (!form.message && !form.stop) form.enforce = false;
	}

	const placeholderHelp = 'Placeholders: {user}, {count}, {limit}, {rule}.';

	// ------------------------------------------------ test
	let testMode = $state<'now' | 'replay'>('now');
	let testDays = $state(7);
	let testBusy = $state(false);
	let testResult = $state<TestResult | null>(null);
	let testError = $state<{ message: string; hint: string } | null>(null);
	const dayOptions = $derived([1, 3, 7, 14, 30].filter((d) => d <= catalog.max_replay_days));

	async function runTest() {
		touched = true;
		testError = null;
		if (Object.keys(built.errors).length) {
			testError = { message: 'Fix the highlighted fields before testing.', hint: '' };
			return;
		}
		testBusy = true;
		try {
			const mode = cond?.replay ? testMode : 'now';
			testResult = await api.post<TestResult>('/api/v1/rules/test', {
				rule: built.input,
				mode,
				days: mode === 'replay' ? testDays : undefined
			});
		} catch (err) {
			testError = errorText(err);
		} finally {
			testBusy = false;
		}
	}

	// ------------------------------------------------ save
	async function save(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		saveError = null;
		if (Object.keys(built.errors).length) {
			await tick();
			const field = document.querySelector<HTMLElement>(`#${uid}-form [aria-invalid="true"]`);
			if (field) field.focus();
			else document.querySelector<HTMLElement>(`#${uid}-form [id$="-err"]`)?.scrollIntoView({ block: 'center' });
			return;
		}
		busy = true;
		try {
			const saved = rule
				? await api.patch<AutomatedRule>(`/api/v1/rules/${rule.id}`, built.input)
				: await api.post<AutomatedRule>('/api/v1/rules', built.input);
			toast(rule ? `Rule “${saved.name}” saved.` : `Rule “${saved.name}” created.`);
			open = false;
			onsaved?.();
		} catch (err) {
			saveError = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

{#snippet err(key: string)}
	{#if errors[key]}<p id="{uid}-{key}-err" class="help text-bad!">{errors[key]}</p>{/if}
{/snippet}

{#snippet listField(id: string, label: string, value: string, set: (v: string) => void, help: string, errKey = '')}
	<div>
		<label class="label" for="{uid}-{id}">{label}</label>
		<textarea
			id="{uid}-{id}"
			class="textarea min-h-14"
			rows="2"
			{value}
			oninput={(e) => set(e.currentTarget.value)}
			aria-invalid={errKey && errors[errKey] ? 'true' : undefined}
			aria-describedby="{uid}-{id}-help"
		></textarea>
		{#if id === 'users' || id === 'xusers'}
			<AddUserField id="{uid}-{id}-add" list={label} {value} onadd={set} />
		{/if}
		<p id="{uid}-{id}-help" class="help">{help}</p>
		{#if errKey}{@render err(errKey)}{/if}
	</div>
{/snippet}

{#snippet actionRow(kind: ActionKind, title: string, detail: string, checked: boolean)}
	{@const a = avail[kind]}
	<label class="flex items-start gap-2 text-sm {a.allowed || checked ? '' : 'cursor-not-allowed opacity-70'}">
		<input
			type="checkbox"
			class="checkbox mt-0.5"
			{checked}
			disabled={!a.allowed && !checked}
			onchange={(e) => setAction(kind, e.currentTarget.checked)}
			aria-describedby="{uid}-act-{kind}"
		/>
		<span class="min-w-0">
			<span class="font-medium text-fg">{title}</span>
			<span id="{uid}-act-{kind}" class="block text-xs {a.allowed ? 'text-subtle' : checked ? 'text-warn' : 'text-subtle'}">
				{a.allowed ? detail : checked ? `${a.reason} It will be skipped; clear it or change the servers.` : a.reason}
			</span>
		</span>
	</label>
	{#if a.allowed && a.unsupported.length && (kind === 'message' || kind === 'stop')}
		<ul class="mt-1 ml-6 space-y-0.5 text-xs text-warn">
			{#each a.unsupported as u (u.name)}<li>Not on {u.name}: {u.reason}.</li>{/each}
		</ul>
	{/if}
{/snippet}


{#snippet targetPicker(legend: string, targets: InfraTarget[], selected: number[], set: (v: number[]) => void, noun: string, describe: (t: InfraTarget) => string)}
	<fieldset>
		<legend class="label">{legend}</legend>
		{#if targets.length === 0 && selected.length === 0}
			<p class="text-sm text-muted">No {noun}s to choose from: the rule applies to every {noun}.</p>
		{:else}
			<div class="grid max-h-48 gap-1 overflow-y-auto sm:grid-cols-2">
				{#each targets as t (t.id)}
					<label class="flex items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-hover">
						<input type="checkbox" class="checkbox" checked={selected.includes(t.id)} onchange={(e) => set(toggleId(selected, t.id, e.currentTarget.checked))} />
						<span class="min-w-0 truncate">{t.name}</span>
						<span class="text-xs text-subtle">{describe(t)}</span>
					</label>
				{/each}
				{#each selected.filter((id) => !targets.some((t) => t.id === id)) as id (id)}
					<label class="flex items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-hover">
						<input type="checkbox" class="checkbox" checked onchange={() => set(selected.filter((x) => x !== id))} />
						<span class="text-muted">#{id} (not visible to your account)</span>
					</label>
				{/each}
			</div>
			<p class="help">None checked means every {noun}, including ones added later.</p>
		{/if}
	</fieldset>
{/snippet}
<Dialog
	bind:open
	title={rule ? `Edit rule “${rule.name}”` : 'New automated rule'}
	description="A condition, who it applies to, and what happens when it matches."
	size="xl"
>
	<div class="grid gap-6 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
		<form id="{uid}-form" class="min-w-0 space-y-6" onsubmit={save} novalidate>
			<div class="grid gap-4 sm:grid-cols-2">
				<div>
					<label class="label" for="{uid}-name">Name</label>
					<input
						id="{uid}-name"
						class="input"
						maxlength="100"
						bind:value={form.name}
						placeholder="e.g. Two streams per account"
						aria-invalid={errors.name ? 'true' : undefined}
						aria-describedby={errors.name ? `${uid}-name-err` : undefined}
					/>
					{@render err('name')}
				</div>
				<div>
					<label class="label" for="{uid}-desc">Description <span class="text-subtle">(optional)</span></label>
					<input id="{uid}-desc" class="input" maxlength="500" bind:value={form.description} />
					{@render err('description')}
				</div>
			</div>

			<fieldset>
				<legend class="label">Condition</legend>
				<div class="max-h-80 space-y-1 overflow-y-auto rounded-md border border-line p-1">
					{#each conditions as c (c.id)}
						<label
							class="flex items-start gap-2 rounded px-2 py-1.5 text-sm {c.available
								? 'cursor-pointer hover:bg-hover ' + (form.condition === c.id ? 'bg-accent-soft' : '')
								: 'cursor-not-allowed opacity-70'}"
						>
							<input
								type="radio"
								name="{uid}-cond"
								class="mt-0.5"
								value={c.id}
								checked={form.condition === c.id}
								disabled={!c.available}
								onchange={() => chooseCondition(c)}
								aria-describedby="{uid}-cond-{c.id}"
							/>
							<span class="min-w-0">
								<span class="flex flex-wrap items-center gap-1.5">
									<span class="font-medium {c.available ? 'text-fg' : 'text-muted'}">{c.name}</span>
									<span class="badge text-subtle">{humanize(c.category)}</span>
									{#if c.observation}<span class="badge text-info">Observation only</span>{/if}
									{#if !c.available}<span class="badge text-subtle">Not available</span>{/if}
								</span>
								<span id="{uid}-cond-{c.id}" class="block text-xs text-subtle">
									{c.available ? c.description : c.reason}
								</span>
							</span>
						</label>
					{/each}
				</div>
				{@render err('condition')}
			</fieldset>

			{#if cond?.available}
				{#if cond.observation}
					<Notice kind="info" title="Observation for review">
						{cond.note ?? ''} This condition is a signal to look into, not evidence of account sharing: VPNs, mobile networks
						and travel all change addresses. It can only notify and never act on viewers.
					</Notice>
				{:else if cond.note}
					<p class="text-xs text-muted">{cond.note}</p>
				{/if}

				{#if cond.params.length}
					<fieldset class="space-y-4 rounded-md border border-line p-3">
						<legend class="px-1 text-xs font-medium text-muted">Thresholds</legend>
						<div class="grid gap-4 sm:grid-cols-2">
							{#each cond.params as p (p.key)}
								{@const key = `param.${p.key}`}
								<div class={p.type === 'list' ? 'sm:col-span-2' : ''}>
									{#if p.type === 'bool'}
										<label class="flex items-start gap-2 text-sm">
											<input
												type="checkbox"
												class="checkbox mt-0.5"
												checked={form.params[p.key] === true}
												onchange={(e) => (form.params[p.key] = e.currentTarget.checked)}
											/>
											<span>
												{p.label}
												<span class="block text-xs text-subtle">{p.description}</span>
											</span>
										</label>
									{:else if p.type === 'enum'}
										<label class="label" for="{uid}-p-{p.key}">{p.label}</label>
										<select
											id="{uid}-p-{p.key}"
											class="select"
											value={String(form.params[p.key] ?? '')}
											onchange={(e) => (form.params[p.key] = e.currentTarget.value)}
										>
											{#each p.options ?? [] as o (o.value)}<option value={o.value}>{o.label}</option>{/each}
										</select>
										<p class="help">{p.description}</p>
									{:else if p.type === 'list'}
										<label class="label" for="{uid}-p-{p.key}">{p.label}</label>
										<textarea
											id="{uid}-p-{p.key}"
											class="textarea min-h-14"
											rows="2"
											value={String(form.params[p.key] ?? '')}
											oninput={(e) => (form.params[p.key] = e.currentTarget.value)}
										></textarea>
										<p class="help">{p.description} One per line or comma-separated; blank means any.</p>
									{:else}
										<label class="label" for="{uid}-p-{p.key}">
											{p.label}{p.unit ? ` (${p.unit})` : ''}
										</label>
										<input
											id="{uid}-p-{p.key}"
											class="input num"
											inputmode={p.type === 'int' ? 'numeric' : 'decimal'}
											value={String(form.params[p.key] ?? '')}
											oninput={(e) => (form.params[p.key] = e.currentTarget.value)}
											aria-invalid={errors[key] ? 'true' : undefined}
											aria-describedby="{uid}-p-{p.key}-help"
										/>
										<p id="{uid}-p-{p.key}-help" class="help">{p.description}</p>
										{@render err(key)}
									{/if}
								</div>
							{/each}
						</div>
					</fieldset>
				{/if}

				<fieldset class="space-y-4 rounded-md border border-line p-3">
					<legend class="px-1 text-xs font-medium text-muted">Applies to</legend>
					<fieldset>
						<legend class="label">Servers</legend>
						<div class="space-y-1">
							<label class="flex items-center gap-2 text-sm">
								<input type="radio" name="{uid}-srv" checked={form.allServers} onchange={() => (form.allServers = true)} />
								All servers, including ones added later
							</label>
							<label class="flex items-center gap-2 text-sm">
								<input
									type="radio"
									name="{uid}-srv"
									checked={!form.allServers}
									onchange={() => (form.allServers = false)}
									disabled={serverChoices.length === 0}
								/>
								Only these servers
							</label>
						</div>
						{#if !form.allServers}
							<div class="mt-2 grid gap-1 pl-6 sm:grid-cols-2">
								{#each serverChoices as s (s.id)}
									<label class="flex items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-hover">
										<input
											type="checkbox"
											class="checkbox"
											checked={form.serverIds.includes(s.id)}
											onchange={(e) => (form.serverIds = toggleId(form.serverIds, s.id, e.currentTarget.checked))}
										/>
										{s.label}
									</label>
								{/each}
							</div>
						{/if}
						{#if serverChoices.length === 0}<p class="help">No enabled servers are visible to your account.</p>{/if}
						{#if cond.category === 'infrastructure'}
							<p class="help">
								Matched by the media server an agent or probe check is linked to. Agents and checks that are not linked
								only match rules for all servers.
							</p>
						{/if}
						{@render err('servers')}
					</fieldset>

					{#if filters.has('agent_ids')}
						{@render targetPicker('Only these agents', catalog.agents ?? [], form.agentIds, (v) => (form.agentIds = v), 'agent', (t) => t.location ?? '')}
					{/if}
					{#if filters.has('check_ids')}
						{@render targetPicker('Only these probe checks', catalog.checks ?? [], form.checkIds, (v) => (form.checkIds = v), 'probe check', (t) => (t.kind ?? '').toUpperCase())}
					{/if}

					{#if filters.has('users')}
						{@render listField('users', 'Only these users', form.users, (v) => (form.users = v), 'Media server user names, one per line or comma-separated. Blank means everyone.')}
					{/if}
					{#if filters.has('clients')}
						{@render listField('clients', 'Only these client apps', form.clients, (v) => (form.clients = v), 'Client application names (case-insensitive). Blank means any client.')}
					{/if}
					{#if filters.has('devices')}
						{@render listField('devices', 'Only these devices', form.devices, (v) => (form.devices = v), 'Device names or ids. Blank means any device.')}
					{/if}
					{#if filters.has('item_types')}
						<fieldset>
							<legend class="label">Item types</legend>
							<div class="flex flex-wrap gap-x-3 gap-y-1">
								{#each ITEM_TYPES as t (t)}
									<label class="flex items-center gap-1.5 text-sm">
										<input
											type="checkbox"
											class="checkbox"
											checked={form.itemTypes.includes(t)}
											onchange={(e) => (form.itemTypes = toggleStr(form.itemTypes, t, e.currentTarget.checked))}
										/>
										{t === 'livetv' ? 'Live TV' : humanize(t)}
									</label>
								{/each}
							</div>
							<p class="help">None checked means every type.</p>
						</fieldset>
					{/if}
					{#if filters.has('libraries')}
						<fieldset>
							<legend class="label">Libraries</legend>
							{#if !can('libraries.view')}
								<p class="text-xs text-subtle">Choosing libraries needs the libraries.view permission.</p>
								{#if form.libraries.length}
									<p class="text-xs text-muted">This rule is limited to {form.libraries.length} saved libraries.</p>
								{/if}
							{:else if librariesError}
								<p class="text-xs text-bad">Libraries could not be loaded: {librariesError}</p>
							{:else if !libraries}
								<div class="skeleton h-8"></div>
							{:else if libraries.length === 0}
								<p class="text-xs text-subtle">No libraries have been synced yet.</p>
							{:else}
								<div class="grid max-h-48 gap-1 overflow-y-auto sm:grid-cols-2">
									{#each libraries.filter((l) => form.allServers || form.serverIds.includes(l.server_id)) as l (l.id)}
										{@const v = `${l.server_id}:${l.remote_id}`}
										<label class="flex items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-hover">
											<input
												type="checkbox"
												class="checkbox"
												checked={form.libraries.includes(v)}
												onchange={(e) => (form.libraries = toggleStr(form.libraries, v, e.currentTarget.checked))}
											/>
											<span class="min-w-0 truncate">{l.name}</span>
											<span class="text-xs text-subtle">{l.server_name}</span>
										</label>
									{/each}
								</div>
							{/if}
							<p class="help">None checked means every library. Sessions whose library is unknown never match a library filter.</p>
						</fieldset>
					{/if}
				</fieldset>

				{#if cond.exceptions.length}
					<fieldset class="space-y-4 rounded-md border border-line p-3">
						<legend class="px-1 text-xs font-medium text-muted">Exceptions</legend>
						<p class="text-xs text-subtle">Sessions matching any exception are ignored entirely.</p>
						{#if exceptions.has('users')}
							{@render listField('xusers', 'Never these users', form.exUsers, (v) => (form.exUsers = v), 'Media server user names, one per line or comma-separated.')}
						{/if}
						{#if exceptions.has('devices')}
							{@render listField('xdevices', 'Never these devices', form.exDevices, (v) => (form.exDevices = v), 'Device names or ids.')}
						{/if}
						{#if exceptions.has('clients')}
							{@render listField('xclients', 'Never these client apps', form.exClients, (v) => (form.exClients = v), 'Client application names.')}
						{/if}
						{#if exceptions.has('ip_ranges')}
							{@render listField('xips', 'Never these addresses', form.exIpRanges, (v) => (form.exIpRanges = v), 'IP addresses or CIDR ranges, e.g. 192.168.0.0/16. Only works where the server reports client addresses.', 'exIpRanges')}
						{/if}
					</fieldset>
				{/if}

				<fieldset class="space-y-4 rounded-md border border-line p-3">
					<legend class="px-1 text-xs font-medium text-muted">Actions</legend>
					<div>
						{@render actionRow('notify', 'Notify', 'Send a notification through the channels below.', form.notify)}
						{#if form.notify && avail.notify.allowed}
							<div class="mt-2 space-y-2 pl-6">
								{#if !canChannels}
									<p class="text-xs text-subtle">Choosing channels needs the notifications.view permission.</p>
								{:else if notifyData.channels.error && !notifyData.channels.data}
									<p class="text-xs text-bad">Channels could not be loaded.</p>
								{:else if channels.length === 0 && notifyData.channels.data}
									<p class="text-xs text-muted">No notification channels exist yet. Create one on the Notifications page.</p>
								{:else}
									<div class="grid gap-1 sm:grid-cols-2">
										{#each channels as ch (ch.id)}
											<label class="flex items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-hover">
												<input
													type="checkbox"
													class="checkbox"
													checked={form.channelIds.includes(ch.id)}
													onchange={(e) => (form.channelIds = toggleId(form.channelIds, ch.id, e.currentTarget.checked))}
												/>
												<span class="min-w-0 truncate">{ch.name}</span>
												<span class="text-xs text-subtle">{ch.enabled ? '' : 'disabled'}</span>
											</label>
										{/each}
									</div>
								{/if}
								{@render err('channels')}
								<label class="flex items-start gap-2 text-sm">
									<input type="checkbox" class="checkbox mt-0.5" bind:checked={form.bypassQuiet} />
									<span>Deliver during channel quiet hours</span>
								</label>
								<p class="text-xs text-subtle">
									Notification rules on the Notifications page can also route the “Automated rule matched” event.
								</p>
							</div>
						{/if}
					</div>

					<div>
						{@render actionRow('message', 'Message the viewer', 'Show a message on the viewer’s screen. Only on servers whose provider supports it.', form.message)}
						{#if form.message}
							<div class="mt-2 space-y-2 pl-6">
								<div>
									<label class="label" for="{uid}-mh">Header <span class="text-subtle">(optional)</span></label>
									<input id="{uid}-mh" class="input" maxlength="100" bind:value={form.messageHeader} placeholder="Message from the server administrator" />
									{@render err('messageHeader')}
								</div>
								<div>
									<label class="label" for="{uid}-mt">Message</label>
									<textarea
										id="{uid}-mt"
										class="textarea min-h-14"
										rows="2"
										maxlength="500"
										bind:value={form.messageText}
										placeholder="e.g. {'{user}'}, this account is limited to {'{limit}'} streams."
										aria-invalid={errors.messageText ? 'true' : undefined}
									></textarea>
									<p class="help">{placeholderHelp}</p>
									{@render err('messageText')}
								</div>
							</div>
						{/if}
					</div>

					<div>
						{@render actionRow('stop', 'Stop the stream', 'Stop playback for the targeted sessions. Only on servers whose provider supports it.', form.stop)}
						{#if form.stop}
							<div class="mt-2 space-y-2 pl-6">
								<label class="label" for="{uid}-st">Reason shown before stopping <span class="text-subtle">(optional)</span></label>
								<textarea id="{uid}-st" class="textarea min-h-14" rows="2" maxlength="500" bind:value={form.stopText}></textarea>
								<p class="help">Sent as a message just before the stop, where the provider supports messages. {placeholderHelp}</p>
								{@render err('stopText')}
							</div>
						{/if}
					</div>
					{@render err('actions')}
				</fieldset>

				<fieldset class="space-y-4 rounded-md border border-line p-3">
					<legend class="px-1 text-xs font-medium text-muted">Timing</legend>
					<div class="grid gap-4 sm:grid-cols-2">
						{#if cond.supports_hold}
							<div>
								<label class="label" for="{uid}-hold">Hold for (minutes)</label>
								<input
									id="{uid}-hold"
									class="input num"
									inputmode="decimal"
									bind:value={form.holdMinutes}
									aria-invalid={errors.hold ? 'true' : undefined}
									aria-describedby="{uid}-hold-help"
								/>
								<p id="{uid}-hold-help" class="help">The condition must stay true this long before the rule fires. 0 fires at once.</p>
								{@render err('hold')}
							</div>
						{/if}
						<div>
							<label class="label" for="{uid}-cool">Cooldown (minutes)</label>
							<input
								id="{uid}-cool"
								class="input num"
								inputmode="decimal"
								bind:value={form.cooldownMinutes}
								aria-invalid={errors.cooldown ? 'true' : undefined}
								aria-describedby="{uid}-cool-help"
							/>
							<p id="{uid}-cool-help" class="help">
								After firing for a user or server, the rule waits this long before firing for the same one again.
							</p>
							{@render err('cooldown')}
						</div>
					</div>
				</fieldset>

				<fieldset class="space-y-4 rounded-md border border-line p-3">
					<legend class="px-1 text-xs font-medium text-muted">Mode</legend>
					<label class="flex items-start gap-2 text-sm">
						<input type="checkbox" class="checkbox mt-0.5" bind:checked={form.dryRun} />
						<span>
							Dry run
							<span class="block text-xs text-subtle">
								Record matches and what would have happened in the activity log, without notifying anyone or acting on viewers.
							</span>
						</span>
					</label>

					{#if wantsEnforcement}
						<div class="space-y-2">
							<label class="flex items-start gap-2 text-sm">
								<input type="checkbox" class="checkbox mt-0.5" bind:checked={form.enforce} />
								<span>
									Allow this rule to act on viewers
									<span class="block text-xs text-subtle">
										Without this, message and stop are only recorded as “skipped” in the activity log.
									</span>
								</span>
							</label>
							{#if form.enforce}
								<Notice kind="warn" title="This rule can message viewers or stop their streams">
									It acts with your permissions: if your account later loses them or is disabled, the rule stops acting.
									{#if form.dryRun}Dry run is on, so nothing happens until you turn it off.{/if}
									{#if globalOff.length}
										Automated {globalOff.join(' and ')} is currently off in Settings, so those actions are skipped until an
										administrator allows them.
									{/if}
								</Notice>
								{#if missingPerms.length}
									<Notice kind="bad" title="Missing permission">
										Your account lacks {missingPerms.join(' and ')}, so this rule cannot be saved with enforcement on.
									</Notice>
								{/if}
							{/if}
							{@render err('enforce')}
						</div>
					{/if}
				</fieldset>
			{/if}

			<label class="flex items-center gap-2 text-sm">
				<input type="checkbox" class="checkbox" bind:checked={form.enabled} />
				Enabled
			</label>

			{#if saveError}<Notice kind="bad" title={saveError.message} hint={saveError.hint} />{/if}
			{#if touched && Object.keys(built.errors).length}
				<p class="text-sm text-bad" role="alert">Fix the highlighted fields before saving.</p>
			{/if}
		</form>

		<aside class="min-w-0 space-y-3 lg:sticky lg:top-0 lg:self-start" aria-labelledby="{uid}-test">
			<section class="rounded-md border border-line">
				<header class="border-b border-line px-3 py-2">
					<h3 id="{uid}-test" class="text-sm font-semibold text-fg">Test this rule</h3>
					<p class="text-xs text-subtle">Uses the form as it is now, saved or not. Tests never notify or act on viewers.</p>
				</header>
				<div class="space-y-3 p-3">
					<fieldset class="space-y-1">
						<legend class="sr-only">Test mode</legend>
						<label class="flex items-center gap-2 text-sm">
							<input type="radio" name="{uid}-tm" value="now" bind:group={testMode} />
							Against current sessions
						</label>
						<label class="flex items-center gap-2 text-sm {cond?.replay ? '' : 'opacity-70'}">
							<input type="radio" name="{uid}-tm" value="replay" bind:group={testMode} disabled={!cond?.replay} />
							Replay the last
							<select
								class="select w-auto py-1 text-xs"
								bind:value={testDays}
								disabled={testMode !== 'replay'}
								aria-label="Days to replay"
							>
								{#each dayOptions as d (d)}<option value={d}>{d === 1 ? '1 day' : `${d} days`}</option>{/each}
							</select>
						</label>
						{#if cond && !cond.replay}
							<p class="help">This condition cannot be replayed from history.</p>
						{:else if cond?.replay_note && testMode === 'replay'}
							<p class="help">{cond.replay_note}</p>
						{/if}
					</fieldset>
					<button type="button" class="btn btn-sm" onclick={runTest} disabled={testBusy || !cond?.available}>
						<Icon name="play" size={14} />
						{testBusy ? 'Testing…' : testMode === 'replay' ? 'Replay' : 'Test now'}
					</button>
					<div aria-live="polite" aria-busy={testBusy}>
						{#if testError}
							<Notice kind="bad" title={testError.message} hint={testError.hint} />
						{:else if testResult}
							<TestResults
								result={testResult}
								subject={cond?.id === 'probe_failures' ? 'probe check' : cond?.category === 'infrastructure' ? 'reporting agent' : 'current session'}
							/>
						{/if}
					</div>
				</div>
			</section>
		</aside>
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={busy}>
			{busy ? 'Saving…' : rule ? 'Save rule' : 'Create rule'}
		</button>
	{/snippet}
</Dialog>
