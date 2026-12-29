<script lang="ts">
	// Create or edit a rule: trigger, routing, conditions, delivery options and
	// templates, with a debounced live preview rendered by the server against
	// sample data.
	import { tick } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { directory } from '../../directory.svelte.ts';
	import { humanize, methodLabel, providerLabel } from '../../format.ts';
	import {
		buildRuleInput,
		buildTemplate,
		formatSeconds,
		GPU_METRICS,
		insertAt,
		ITEM_TYPES,
		METHODS,
		newRuleForm,
		OUTCOMES,
		PROBE_STATUSES,
		ruleFormFrom,
		DIRECTIONS,
		TEMP_SOURCES,
		type InfraTarget,
		type PreviewResult,
		type Rule,
		type RuleForm,
		type TemplateField
	} from '../../notifications.ts';
	import { notifyData } from '../../notify-data.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import Dialog from '../Dialog.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import AddUserField from '../people/AddUserField.svelte';
	import SeverityMark from './SeverityMark.svelte';

	interface Props {
		open: boolean;
		/** The rule to edit; null creates a new one. */
		rule: Rule | null;
		onsaved?: (r: Rule) => void;
	}
	let { open = $bindable(), rule, onsaved }: Props = $props();

	const uid = `rule-${Math.random().toString(36).slice(2, 8)}`;
	let form = $state<RuleForm>(newRuleForm());
	let touched = $state(false);
	let busy = $state(false);
	let saveError = $state<{ message: string; hint: string } | null>(null);

	const triggers = $derived(notifyData.triggerList);
	const trigger = $derived(notifyData.trigger(form.trigger));
	const channels = $derived(notifyData.channels.data ?? []);
	const servers = $derived(directory.options);
	const conds = $derived(new Set<string>(trigger?.conditions ?? []));
	const resourceTrigger = $derived(conds.has('threshold_percent') || conds.has('hysteresis'));
	const netTrigger = $derived(conds.has('min_mbps') && conds.has('interfaces'));
	const agentTargets = $derived(
		resourceTrigger ? notifyData.agents.filter((a) => a.metrics || form.agentIds.includes(a.id)) : notifyData.agents
	);
	const serverName = (id: number | null) => (id ? (servers.find((s) => s.id === id)?.name ?? `Server ${id}`) : 'not linked');

	const allChannelIds = $derived([
		...form.channelIds,
		...(trigger?.supports_escalation && form.escalate ? form.escalateChannelIds : [])
	]);
	const usesDiscord = $derived(allChannelIds.some((id) => notifyData.channel(id)?.kind === 'discord'));
	const built = $derived(buildRuleInput(form, trigger, usesDiscord));
	const errors = $derived(touched ? built.errors : {});

	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			form = rule ? ruleFormFrom(rule) : newRuleForm(triggers.find((t) => t.available)?.id ?? '');
			touched = false;
			saveError = null;
			previewTarget = '';
			preview = null;
			previewError = null;
			lastField = null;
		}
		wasOpen = open;
	});

	function chooseTrigger(id: string) {
		const t = notifyData.trigger(id);
		if (!t?.available) return;
		form.trigger = id;
		if (!t.supports_escalation) form.escalate = false;
	}

	function toggleId(list: number[], id: number, on: boolean): number[] {
		return on ? (list.includes(id) ? list : [...list, id]) : list.filter((x) => x !== id);
	}

	// ------------------------------------------------ template field insertion
	let bodyEl: HTMLTextAreaElement | undefined = $state();
	let lastField: { el: HTMLInputElement | HTMLTextAreaElement; set: (v: string) => void } | null = null;
	const bodySetter = (v: string) => (form.body = v);

	function track(el: HTMLInputElement | HTMLTextAreaElement, set: (v: string) => void) {
		lastField = { el, set };
	}

	async function insert(text: string, caretBack = 0) {
		const target = lastField ?? (bodyEl ? { el: bodyEl, set: bodySetter } : null);
		if (!target) return;
		const { el, set } = target;
		const start = el.selectionStart ?? el.value.length;
		const end = el.selectionEnd ?? start;
		const r = insertAt(el.value, start, end, text);
		set(r.value);
		await tick();
		el.focus();
		const caret = r.caret - caretBack;
		el.setSelectionRange(caret, caret);
	}

	function insertField(f: TemplateField) {
		void insert(`{{.${f.name}}}`);
	}

	function insertFunc(f: TemplateField) {
		// "{{upper }}" with the caret before the closing braces.
		void insert(`{{${f.name} }}`, 2);
	}

	// ------------------------------------------------ live preview
	let previewTarget = $state(''); // '' = first selected channel, 'ch:<id>' or 'kind:<kind>'
	let preview = $state<PreviewResult | null>(null);
	let previewError = $state<{ message: string; hint: string } | null>(null);
	let previewBusy = $state(false);

	const targetOptions = $derived([
		...form.channelIds
			.map((id) => notifyData.channel(id))
			.filter((c) => c !== null)
			.map((c) => ({ value: `ch:${c.id}`, label: `${c.name} (${notifyData.kindName(c.kind)})` })),
		...(notifyData.kinds.data ?? [])
			.filter((k) => k.available)
			.map((k) => ({ value: `kind:${k.kind}`, label: `${k.name} format` }))
	]);
	const effectiveTarget = $derived(
		previewTarget && targetOptions.some((o) => o.value === previewTarget)
			? previewTarget
			: form.channelIds.length && targetOptions[0]
				? targetOptions[0].value
				: 'kind:webhook'
	);
	const previewKind = $derived(
		effectiveTarget.startsWith('ch:')
			? (notifyData.channel(Number(effectiveTarget.slice(3)))?.kind ?? '')
			: effectiveTarget.slice(5)
	);
	const previewBody = $derived.by(() => {
		if (!trigger?.available) return null;
		const tpl = buildTemplate(form, usesDiscord || previewKind === 'discord');
		const target = effectiveTarget.startsWith('ch:')
			? { channel_id: Number(effectiveTarget.slice(3)) }
			: { kind: effectiveTarget.slice(5) };
		return JSON.stringify({ trigger: trigger.id, template: tpl, ...target });
	});

	$effect(() => {
		const body = previewBody;
		if (!open || !body) return;
		const ctrl = new AbortController();
		const timer = setTimeout(async () => {
			previewBusy = true;
			try {
				preview = await api.post<PreviewResult>('/api/v1/notifications/preview', JSON.parse(body), {
					signal: ctrl.signal
				});
				previewError = null;
			} catch (err) {
				if (ctrl.signal.aborted) return;
				previewError = errorText(err);
			} finally {
				if (!ctrl.signal.aborted) previewBusy = false;
			}
		}, 400);
		return () => {
			clearTimeout(timer);
			ctrl.abort();
		};
	});

	const payloadText = $derived(preview ? JSON.stringify(preview.payload, null, 2) : '');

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
				? await api.patch<Rule>(`/api/v1/notifications/rules/${rule.id}`, built.input)
				: await api.post<Rule>('/api/v1/notifications/rules', built.input);
			toast(rule ? `Rule “${saved.name}” saved.` : `Rule “${saved.name}” created.`);
			open = false;
			void notifyData.loadRules();
			onsaved?.(saved);
		} catch (err) {
			saveError = errorText(err);
		} finally {
			busy = false;
		}
	}

	const embedFieldMax = 25;
</script>

{#snippet err(key: string)}
	{#if errors[key]}<p id="{uid}-{key}-err" class="help text-bad!">{errors[key]}</p>{/if}
{/snippet}

{#snippet channelChecks(selected: number[], onchange: (id: number, on: boolean) => void, name: string)}
	<div class="grid gap-1 sm:grid-cols-2">
		{#each channels as ch (ch.id)}
			<label class="flex items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-hover">
				<input
					type="checkbox"
					class="checkbox"
					name="{uid}-{name}"
					checked={selected.includes(ch.id)}
					onchange={(e) => onchange(ch.id, e.currentTarget.checked)}
				/>
				<span class="min-w-0 truncate">{ch.name}</span>
				<span class="text-xs text-subtle">{notifyData.kindName(ch.kind)}{ch.enabled ? '' : ', disabled'}</span>
			</label>
		{/each}
	</div>
{/snippet}

{#snippet idPicker(legend: string, key: string, targets: InfraTarget[], selected: number[], set: (v: number[]) => void, noun: string, describe: (t: InfraTarget) => string)}
	<fieldset>
		<legend class="label">{legend}</legend>
		{#if targets.length === 0 && selected.length === 0}
			<p class="text-sm text-muted">No {noun} to choose from: the rule applies to every {noun.replace(/s$/, '')}.</p>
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
			<p class="help">None checked means every {noun.replace(/s$/, '')}, including ones added later.</p>
		{/if}
		{@render err(key)}
	</fieldset>
{/snippet}

{#snippet chipGroup(legend: string, options: string[], selected: string[], set: (v: string[]) => void, labelOf: (v: string) => string, help: string)}
	<fieldset>
		<legend class="label">{legend}</legend>
		<div class="flex flex-wrap gap-x-3 gap-y-1">
			{#each options as o (o)}
				<label class="flex items-center gap-1.5 text-sm">
					<input
						type="checkbox"
						class="checkbox"
						checked={selected.includes(o)}
						onchange={(e) => set(e.currentTarget.checked ? [...selected, o] : selected.filter((x) => x !== o))}
					/>
					{labelOf(o)}
				</label>
			{/each}
		</div>
		<p class="help">{help}</p>
	</fieldset>
{/snippet}

<Dialog
	bind:open
	title={rule ? `Edit rule “${rule.name}”` : 'New rule'}
	description="Which events notify which channels, and how the message looks."
	size="xl"
>
	{#if notifyData.triggers.error}
		<ErrorState error={notifyData.triggers.error} what="notification triggers" />
	{:else}
		<div class="grid gap-6 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
			<form id="{uid}-form" class="min-w-0 space-y-6" onsubmit={save} novalidate>
				<div>
					<label class="label" for="{uid}-name">Name</label>
					<input
						id="{uid}-name"
						class="input"
						maxlength="100"
						bind:value={form.name}
						placeholder="e.g. Server down alerts"
						aria-invalid={errors.name ? 'true' : undefined}
						aria-describedby={errors.name ? `${uid}-name-err` : undefined}
					/>
					{@render err('name')}
				</div>

				<fieldset>
					<legend class="label">Trigger</legend>
					<div class="max-h-72 space-y-1 overflow-y-auto rounded-md border border-line p-1">
						{#each triggers as t (t.id)}
							<label
								class="flex items-start gap-2 rounded px-2 py-1.5 text-sm {t.available
									? 'cursor-pointer hover:bg-hover ' + (form.trigger === t.id ? 'bg-accent-soft' : '')
									: 'cursor-not-allowed opacity-70'}"
							>
								<input
									type="radio"
									name="{uid}-trigger"
									class="mt-0.5"
									value={t.id}
									checked={form.trigger === t.id}
									disabled={!t.available}
									onchange={() => chooseTrigger(t.id)}
									aria-describedby="{uid}-trg-{t.id}"
								/>
								<span class="min-w-0">
									<span class="flex flex-wrap items-center gap-1.5">
										<span class="font-medium {t.available ? 'text-fg' : 'text-muted'}">{t.name}</span>
										{#if t.available}
											<SeverityMark severity={t.severity} showLabel />
										{:else}
											<span class="badge text-subtle">Unavailable</span>
										{/if}
									</span>
									<span id="{uid}-trg-{t.id}" class="block text-xs text-muted">
										{t.available ? t.description : t.reason}
									</span>
								</span>
							</label>
						{/each}
					</div>
					{@render err('trigger')}
				</fieldset>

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
								disabled={servers.length === 0}
							/>
							Only these servers
						</label>
					</div>
					{#if !form.allServers}
						<div class="mt-2 grid gap-1 pl-6 sm:grid-cols-2">
							{#each servers as s (s.id)}
								<label class="flex items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-hover">
									<input
										type="checkbox"
										class="checkbox"
										checked={form.serverIds.includes(s.id)}
										onchange={(e) => (form.serverIds = toggleId(form.serverIds, s.id, e.currentTarget.checked))}
									/>
									{s.name} <span class="text-xs text-subtle">({providerLabel(s.provider)})</span>
								</label>
							{/each}
						</div>
					{/if}
					{#if servers.length === 0}<p class="help">No servers are visible to your account.</p>{/if}
					{#if trigger?.infrastructure}
						<p class="help">
							Infrastructure alerts are routed by the media server an agent or probe check is linked to. Agents and checks
							that are not linked only match rules for all servers.
						</p>
					{/if}
					{@render err('servers')}
				</fieldset>

				<fieldset>
					<legend class="label">Channels</legend>
					{#if channels.length === 0}
						<p class="text-sm text-muted">No channels exist yet. Create one on the Channels tab first.</p>
					{:else}
						{@render channelChecks(form.channelIds, (id, on) => (form.channelIds = toggleId(form.channelIds, id, on)), 'ch')}
					{/if}
					{@render err('channels')}
				</fieldset>

				{#if trigger?.available}
					<fieldset class="space-y-4 rounded-md border border-line p-3">
						<legend class="px-1 text-xs font-medium text-muted">Conditions</legend>
						{#if conds.size === 0}
							<p class="text-sm text-muted">This trigger has no conditions: every matching event notifies.</p>
						{/if}
						{#if conds.has('users')}
							<div>
								<label class="label" for="{uid}-users">Only these users</label>
								<textarea id="{uid}-users" class="textarea min-h-14" rows="2" bind:value={form.users}></textarea>
								<AddUserField id="{uid}-users-add" list="Only these users" value={form.users} onadd={(v) => (form.users = v)} />
								<p class="help">Media server user names, one per line or comma-separated (case-insensitive). Blank means everyone.</p>
							</div>
						{/if}
						{#if conds.has('exclude_users')}
							<div>
								<label class="label" for="{uid}-xusers">Never these users</label>
								<textarea id="{uid}-xusers" class="textarea min-h-14" rows="2" bind:value={form.excludeUsers}></textarea>
								<AddUserField id="{uid}-xusers-add" list="Never these users" value={form.excludeUsers} onadd={(v) => (form.excludeUsers = v)} />
							</div>
						{/if}
						{#if conds.has('clients')}
							<div>
								<label class="label" for="{uid}-clients">Only these client apps</label>
								<textarea id="{uid}-clients" class="textarea min-h-14" rows="2" bind:value={form.clients}></textarea>
								<p class="help">Client application names (case-insensitive). Blank means any client.</p>
							</div>
						{/if}
						{#if conds.has('item_types')}
							{@render chipGroup('Item types', ITEM_TYPES, form.itemTypes, (v) => (form.itemTypes = v), (v) => (v === 'livetv' ? 'Live TV' : humanize(v)), 'None checked means every type.')}
						{/if}
						{#if conds.has('methods')}
							{@render chipGroup('Playback methods', METHODS, form.methods, (v) => (form.methods = v), methodLabel, 'None checked means every method.')}
						{/if}
						{#if conds.has('outcomes')}
							{@render chipGroup('Outcomes', OUTCOMES, form.outcomes, (v) => (form.outcomes = v), humanize, 'None checked means every outcome.')}
						{/if}
						<div class="grid gap-4 sm:grid-cols-2">
							{#if conds.has('min_watched_minutes')}
								<div>
									<label class="label" for="{uid}-mwm">Minimum watched minutes</label>
									<input id="{uid}-mwm" class="input num" inputmode="numeric" bind:value={form.minWatchedMinutes} placeholder="0" aria-invalid={errors.min_watched_minutes ? 'true' : undefined} />
									{@render err('min_watched_minutes')}
								</div>
							{/if}
							{#if conds.has('min_transcodes')}
								<div>
									<label class="label" for="{uid}-mtc">Concurrent transcodes threshold</label>
									<input id="{uid}-mtc" class="input num" inputmode="numeric" bind:value={form.minTranscodes} placeholder="3" aria-invalid={errors.min_transcodes ? 'true' : undefined} />
									<p class="help">Blank uses 3.</p>
									{@render err('min_transcodes')}
								</div>
							{/if}
							{#if conds.has('min_source_height')}
								<div>
									<label class="label" for="{uid}-msh">Source video at least (pixels tall)</label>
									<input id="{uid}-msh" class="input num" inputmode="numeric" bind:value={form.minSourceHeight} placeholder="any" aria-invalid={errors.min_source_height ? 'true' : undefined} />
									<p class="help">Use 2000 for 4K. Setting either height limit counts only streams whose video is transcoded.</p>
									{@render err('min_source_height')}
								</div>
							{/if}
							{#if conds.has('max_output_height')}
								<div>
									<label class="label" for="{uid}-moh">Delivered video at most (pixels tall)</label>
									<input id="{uid}-moh" class="input num" inputmode="numeric" bind:value={form.maxOutputHeight} placeholder="any" aria-invalid={errors.max_output_height ? 'true' : undefined} />
									<p class="help">Use 1080 with 2000 above to be told only about 4K video transcoded down to 1080p or lower.</p>
									{@render err('max_output_height')}
								</div>
							{/if}
							{#if conds.has('min_mbps')}
								<div>
									<label class="label" for="{uid}-mbps">{netTrigger ? 'Throughput at or above (Mbit/s, required)' : 'Bandwidth threshold (Mbit/s, required)'}</label>
									<input id="{uid}-mbps" class="input num" inputmode="decimal" bind:value={form.minMbps} aria-invalid={errors.min_mbps ? 'true' : undefined} />
									<p class="help">
										{netTrigger
											? 'Measured by the agent from the interface byte counters, per interface and direction. A counter reset or an agent restart is missing data, not a spike.'
											: 'Compared with the estimated bitrate servers report, not a measurement.'}
									</p>
									{@render err('min_mbps')}
								</div>
							{/if}
							{#if conds.has('days_before')}
								<div>
									<label class="label" for="{uid}-days">Days before expiry</label>
									<input id="{uid}-days" class="input num" inputmode="numeric" bind:value={form.daysBefore} placeholder="14" aria-invalid={errors.days_before ? 'true' : undefined} />
									<p class="help">Blank uses 14.</p>
									{@render err('days_before')}
								</div>
							{/if}
							{#if conds.has('threshold_percent')}
								<div>
									<label class="label" for="{uid}-thr">{conds.has('min_free_gib') ? 'Used at or above (%)' : 'At or above (%)'}</label>
									<input id="{uid}-thr" class="input num" inputmode="decimal" bind:value={form.thresholdPercent} placeholder="90" aria-invalid={errors.threshold_percent ? 'true' : undefined} />
									<p class="help">
										{conds.has('min_free_gib')
											? 'Blank turns the percentage limit off when a free space limit is set; with neither, 90 % is used.'
											: form.trigger === 'container_cpu'
												? '100 % is one full CPU core, so a busy container can go past 100 (up to 10000). Blank uses 90 %.'
												: 'Blank uses 90 %.'}
									</p>
									{@render err('threshold_percent')}
								</div>
							{/if}
							{#if conds.has('min_free_gib')}
								<div>
									<label class="label" for="{uid}-free">Free space below (GiB)</label>
									<input id="{uid}-free" class="input num" inputmode="decimal" bind:value={form.minFreeGib} placeholder="off" aria-invalid={errors.min_free_gib ? 'true' : undefined} />
									<p class="help">Notifies when a mount point has less free space than this. Blank turns it off.</p>
									{@render err('min_free_gib')}
								</div>
							{/if}
							{#if conds.has('threshold_celsius')}
								<div>
									<label class="label" for="{uid}-celsius">At or above (°C)</label>
									<input id="{uid}-celsius" class="input num" inputmode="decimal" bind:value={form.thresholdCelsius} placeholder="85" aria-invalid={errors.threshold_celsius ? 'true' : undefined} />
									<p class="help">Blank uses 85 °C. Each sensor and GPU is checked on its own.</p>
									{@render err('threshold_celsius')}
								</div>
							{/if}
							{#if conds.has('min_errors_per_minute')}
								<div>
									<label class="label" for="{uid}-errs">Errors per minute at or above</label>
									<input id="{uid}-errs" class="input num" inputmode="decimal" bind:value={form.minErrorsPerMinute} placeholder="1" aria-invalid={errors.min_errors_per_minute ? 'true' : undefined} />
									<p class="help">Blank uses 1. Errors counted by the interface since the previous report, scaled to one minute.</p>
									{@render err('min_errors_per_minute')}
								</div>
							{/if}
							{#if conds.has('threshold_mib')}
								<div>
									<label class="label" for="{uid}-mib">Memory at or above (MiB, required)</label>
									<input id="{uid}-mib" class="input num" inputmode="decimal" bind:value={form.thresholdMib} aria-invalid={errors.threshold_mib ? 'true' : undefined} />
									<p class="help">Compared with the container's cgroup memory use.</p>
									{@render err('threshold_mib')}
								</div>
							{/if}
							{#if conds.has('hysteresis')}
								<div>
									<label class="label" for="{uid}-hyst">Re-arm margin</label>
									<input id="{uid}-hyst" class="input num" inputmode="decimal" bind:value={form.hysteresis} placeholder="0" aria-invalid={errors.hysteresis ? 'true' : undefined} />
									<p class="help">After notifying, the reading must fall this far below the threshold (same unit) before it can notify again. Blank re-arms as soon as it is below the threshold.</p>
									{@render err('hysteresis')}
								</div>
							{/if}
							{#if conds.has('hold_minutes')}
								<div>
									<label class="label" for="{uid}-hold">{resourceTrigger ? 'Hold for (minutes)' : form.trigger === 'agent_online' || form.trigger === 'probe_recovered' ? 'Only after an outage of at least (minutes)' : 'Wait before notifying (minutes)'}</label>
									<input id="{uid}-hold" class="input num" inputmode="numeric" bind:value={form.holdMinutes} placeholder="0" aria-invalid={errors.hold_minutes ? 'true' : undefined} />
									<p class="help">
										{resourceTrigger
											? 'The reading must stay over the limit in every report for this long. A report without the value restarts the wait.'
											: form.trigger === 'agent_online' || form.trigger === 'probe_recovered'
												? 'Shorter outages do not notify when they end. Blank notifies after every outage.'
												: 'Notifies only if the problem still lasts this long. Blank notifies right away.'}
									</p>
									{@render err('hold_minutes')}
								</div>
							{/if}
						</div>
						{#if conds.has('cdn_metric')}
							<div class="grid gap-4 sm:grid-cols-2">
								<div>
									<label class="label" for="{uid}-cdnm">Measurement</label>
									<select id="{uid}-cdnm" class="select" bind:value={form.cdnMetric}>
										<option value="throughput">Single-connection throughput</option>
										<option value="ttfb">Time to first byte</option>
									</select>
									<p class="help">From endpoint group comparisons, measured from the Waywatch host, not from viewers.</p>
								</div>
								<div>
									<label class="label" for="{uid}-cdnr">Consecutive comparisons</label>
									<input id="{uid}-cdnr" class="input num" inputmode="numeric" bind:value={form.consecutiveRuns} placeholder="3" aria-invalid={errors.consecutive_runs ? 'true' : undefined} />
									<p class="help">How many comparisons in a row must show it (1 to 20). A comparison that could not measure never counts.</p>
									{@render err('consecutive_runs')}
								</div>
								<div>
									<label class="label" for="{uid}-cdnl">{form.cdnMetric === 'ttfb' ? 'First byte above (ms)' : 'Throughput below (Mbit/s)'}</label>
									<input id="{uid}-cdnl" class="input num" inputmode="decimal" bind:value={form.cdnLimit} placeholder="off" aria-invalid={errors.cdn_limit ? 'true' : undefined} />
									<p class="help">Absolute limit. Blank turns it off.</p>
									{@render err('cdn_limit')}
								</div>
								<div>
									<label class="label" for="{uid}-cdnp">Worse than the origin by more than (%)</label>
									<input id="{uid}-cdnp" class="input num" inputmode="decimal" bind:value={form.cdnSlowerPercent} placeholder="off" aria-invalid={errors.cdn_slower_percent ? 'true' : undefined} />
									<p class="help">Compared with the group's origin endpoint in the same comparison. Blank turns it off.</p>
									{@render err('cdn_slower_percent')}
								</div>
							</div>
						{/if}
						{#if conds.has('gpu_metrics')}
							{@render chipGroup('GPU measurements', GPU_METRICS.map((m) => m.id), form.gpuMetrics, (v) => (form.gpuMetrics = v), (v) => GPU_METRICS.find((m) => m.id === v)?.label ?? v, 'None checked means any measurement the agent reports. Hosts or GPUs that do not report a measurement never match it.')}
						{/if}
						{#if conds.has('probe_statuses')}
							{@render chipGroup('Notify when', PROBE_STATUSES.map((m) => m.id), form.probeStatuses, (v) => (form.probeStatuses = v), (v) => PROBE_STATUSES.find((m) => m.id === v)?.label ?? v, 'None checked means both. The message says whether the failure is regional or from every location.')}
						{/if}
						{#if conds.has('temp_sources')}
							{@render chipGroup('Sources', TEMP_SOURCES.map((m) => m.id), form.tempSources, (v) => (form.tempSources = v), (v) => TEMP_SOURCES.find((m) => m.id === v)?.label ?? v, 'None checked means both. Hosts without readable sensors (most virtual machines, macOS, many Windows PCs) never match.')}
						{/if}
						{#if conds.has('sensors')}
							<div>
								<label class="label" for="{uid}-sensors">Only these sensors</label>
								<textarea id="{uid}-sensors" class="textarea min-h-14" rows="2" bind:value={form.sensors}></textarea>
								<p class="help">Sensor or GPU labels exactly as the agent reports them, one per line. Blank checks every sensor.</p>
							</div>
						{/if}
						{#if conds.has('directions')}
							{@render chipGroup('Directions', DIRECTIONS.map((m) => m.id), form.directions, (v) => (form.directions = v), (v) => DIRECTIONS.find((m) => m.id === v)?.label ?? v, 'None checked means both.')}
						{/if}
						{#if conds.has('interfaces')}
							<div>
								<label class="label" for="{uid}-ifaces">Only these interfaces</label>
								<textarea id="{uid}-ifaces" class="textarea min-h-14" rows="2" bind:value={form.interfaces}></textarea>
								<p class="help">Interface names exactly as the agent reports them (for example eth0), one per line. Blank checks every interface.</p>
							</div>
						{/if}
						{#if conds.has('containers')}
							<div>
								<label class="label" for="{uid}-containers">Only these containers</label>
								<textarea id="{uid}-containers" class="textarea min-h-14" rows="2" bind:value={form.containers}></textarea>
								<p class="help">Container ids as the agent reports them (a prefix is enough), one per line. Blank checks every container. Linux agents with cgroup v2 only.</p>
							</div>
						{/if}
						{#if conds.has('mounts')}
							<div>
								<label class="label" for="{uid}-mounts">Only these mount points</label>
								<textarea id="{uid}-mounts" class="textarea min-h-14" rows="2" bind:value={form.mounts}></textarea>
								<p class="help">Exactly as the agent reports them (for example / or C:), one per line. Blank checks every mount point.</p>
							</div>
						{/if}
						{#if conds.has('agents')}
							{@render idPicker('Only these agents', 'agents', agentTargets, form.agentIds, (v) => (form.agentIds = v), 'agents', (t) => [t.location, serverName(t.server_id)].filter(Boolean).join(', '))}
						{/if}
						{#if conds.has('checks')}
							{@render idPicker('Only these probe checks', 'checks', notifyData.checks, form.checkIds, (v) => (form.checkIds = v), 'probe checks', (t) => [t.kind?.toUpperCase(), serverName(t.server_id)].filter(Boolean).join(', '))}
						{/if}
					</fieldset>

					<fieldset class="space-y-4 rounded-md border border-line p-3">
						<legend class="px-1 text-xs font-medium text-muted">Delivery</legend>
						<div>
							<label class="label" for="{uid}-cool">Cooldown (seconds)</label>
							<input
								id="{uid}-cool"
								class="input num max-w-40"
								inputmode="numeric"
								bind:value={form.cooldown}
								placeholder={String(trigger.default_cooldown_seconds)}
								aria-invalid={errors.cooldown ? 'true' : undefined}
								aria-describedby="{uid}-cool-help"
							/>
							<p id="{uid}-cool-help" class="help">
								After notifying, repeat events with the same key ({trigger.dedup_key}) are suppressed for this long. Blank uses
								the trigger default: {formatSeconds(trigger.default_cooldown_seconds)}.
							</p>
							{@render err('cooldown')}
						</div>
						<label class="flex items-start gap-2 text-sm">
							<input type="checkbox" class="checkbox mt-0.5" bind:checked={form.bypassQuiet} />
							<span>
								Deliver during channel quiet hours
								<span class="block text-xs text-subtle">Use for urgent events such as a server going offline.</span>
							</span>
						</label>
						{#if trigger.supports_escalation}
							<div class="space-y-3">
								<label class="flex items-start gap-2 text-sm">
									<input type="checkbox" class="checkbox mt-0.5" bind:checked={form.escalate} />
									<span>
										Escalate if the server is still offline
										<span class="block text-xs text-subtle">Sends one extra critical message per outage to the escalation channels.</span>
									</span>
								</label>
								{#if form.escalate}
									<div class="space-y-3 pl-6">
										<div>
											<label class="label" for="{uid}-esc">After (minutes)</label>
											<input id="{uid}-esc" class="input num max-w-40" inputmode="numeric" bind:value={form.escalateAfter} aria-invalid={errors.escalateAfter ? 'true' : undefined} />
											{@render err('escalateAfter')}
										</div>
										<fieldset>
											<legend class="label">Escalation channels</legend>
											{@render channelChecks(
												form.escalateChannelIds,
												(id, on) => (form.escalateChannelIds = toggleId(form.escalateChannelIds, id, on)),
												'esc'
											)}
											{@render err('escalateChannels')}
										</fieldset>
									</div>
								{/if}
							</div>
						{/if}
					</fieldset>

					<fieldset class="space-y-4 rounded-md border border-line p-3">
						<legend class="px-1 text-xs font-medium text-muted">Message</legend>
						<p class="text-xs text-subtle">
							Go templates. Leave blank to use the trigger’s default. Use the field list beside the preview to insert values.
						</p>
						<div>
							<label class="label" for="{uid}-title">Title</label>
							<input
								id="{uid}-title"
								class="input font-mono text-xs"
								bind:value={form.title}
								onfocus={(e) => track(e.currentTarget, (v) => (form.title = v))}
								placeholder="Default title"
							/>
						</div>
						<div>
							<label class="label" for="{uid}-body">Body</label>
							<textarea
								id="{uid}-body"
								class="textarea"
								rows="4"
								bind:this={bodyEl}
								bind:value={form.body}
								onfocus={(e) => track(e.currentTarget, bodySetter)}
								placeholder="Default body"
							></textarea>
						</div>

						{#if usesDiscord}
							<div class="space-y-4 border-t border-line pt-4">
								<p class="eyebrow">Discord</p>
								<div>
									<label class="label" for="{uid}-dmode">Message style</label>
									<select id="{uid}-dmode" class="select max-w-xs" bind:value={form.discordMode}>
										<option value="">Embed (default)</option>
										<option value="embed">Embed</option>
										<option value="text">Plain text</option>
										<option value="both">Text and embed</option>
									</select>
								</div>
								{#if form.discordMode === 'text' || form.discordMode === 'both'}
									<div>
										<label class="label" for="{uid}-dcontent">Text</label>
										<textarea
											id="{uid}-dcontent"
											class="textarea min-h-16"
											rows="3"
											bind:value={form.discordContent}
											onfocus={(e) => track(e.currentTarget, (v) => (form.discordContent = v))}
											placeholder="Blank uses the title and body"
										></textarea>
									</div>
								{/if}
								{#if form.discordMode !== 'text'}
									<div class="grid gap-3 sm:grid-cols-2">
										<div>
											<label class="label" for="{uid}-etitle">Embed title</label>
											<input id="{uid}-etitle" class="input font-mono text-xs" bind:value={form.embedTitle} onfocus={(e) => track(e.currentTarget, (v) => (form.embedTitle = v))} placeholder="Blank uses the title" />
										</div>
										<div>
											<label class="label" for="{uid}-eurl">Embed link URL</label>
											<input id="{uid}-eurl" class="input font-mono text-xs" bind:value={form.embedUrl} onfocus={(e) => track(e.currentTarget, (v) => (form.embedUrl = v))} />
										</div>
									</div>
									<div>
										<label class="label" for="{uid}-edesc">Embed description</label>
										<textarea id="{uid}-edesc" class="textarea min-h-16" rows="3" bind:value={form.embedDescription} onfocus={(e) => track(e.currentTarget, (v) => (form.embedDescription = v))} placeholder="Blank uses the body"></textarea>
									</div>
									<div class="grid gap-3 sm:grid-cols-2">
										<div>
											<label class="label" for="{uid}-efoot">Embed footer</label>
											<input id="{uid}-efoot" class="input font-mono text-xs" bind:value={form.embedFooter} onfocus={(e) => track(e.currentTarget, (v) => (form.embedFooter = v))} placeholder="Waywatch · server name" />
										</div>
										<fieldset>
											<legend class="label">Embed colour</legend>
											<div class="flex items-center gap-2">
												<label class="flex items-center gap-1.5 text-sm">
													<input type="checkbox" class="checkbox" bind:checked={form.embedColorOn} />
													Custom
												</label>
												{#if form.embedColorOn}
													<input type="color" class="h-8 w-10 cursor-pointer rounded border border-line-strong bg-sunken" bind:value={form.embedColor} aria-label="Embed colour picker" />
													<input class="input num w-28 font-mono text-xs" bind:value={form.embedColor} aria-label="Embed colour as #RRGGBB" aria-invalid={errors.embedColor ? 'true' : undefined} />
												{:else}
													<span class="text-xs text-subtle">By severity</span>
												{/if}
											</div>
											{@render err('embedColor')}
										</fieldset>
									</div>
									<fieldset>
										<legend class="label">Embed fields</legend>
										{#if form.embedFields.length === 0}<p class="text-xs text-subtle">None.</p>{/if}
										<ul class="space-y-2">
											{#each form.embedFields as f, i (i)}
												<li class="grid grid-cols-[1fr_1fr_auto_auto] items-center gap-2">
													<input class="input font-mono text-xs" bind:value={f.name} onfocus={(e) => track(e.currentTarget, (v) => (f.name = v))} aria-label="Field {i + 1} name" placeholder="Name" />
													<input class="input font-mono text-xs" bind:value={f.value} onfocus={(e) => track(e.currentTarget, (v) => (f.value = v))} aria-label="Field {i + 1} value" placeholder="Value" />
													<label class="flex items-center gap-1 text-xs text-muted">
														<input type="checkbox" class="checkbox" bind:checked={f.inline} /> Inline
													</label>
													<button type="button" class="btn btn-ghost btn-icon btn-sm" onclick={() => form.embedFields.splice(i, 1)}>
														<Icon name="trash" size={14} /><span class="sr-only">Remove field {i + 1}</span>
													</button>
												</li>
											{/each}
										</ul>
										<button
											type="button"
											class="btn btn-sm mt-2"
											disabled={form.embedFields.length >= embedFieldMax}
											onclick={() => form.embedFields.push({ name: '', value: '', inline: true })}
										>
											<Icon name="plus" size={14} /> Add field
										</button>
									</fieldset>
								{/if}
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

			<aside class="min-w-0 space-y-4 lg:sticky lg:top-0 lg:self-start" aria-label="Preview and template help">
				<section class="rounded-md border border-line" aria-labelledby="{uid}-pv">
					<header class="flex flex-wrap items-center justify-between gap-2 border-b border-line px-3 py-2">
						<h3 id="{uid}-pv" class="text-sm font-semibold text-fg">Preview</h3>
						<label class="flex items-center gap-2 text-xs text-muted">
							As
							<select
								class="select w-auto max-w-[14rem] py-1 text-xs"
								value={effectiveTarget}
								onchange={(e) => (previewTarget = e.currentTarget.value)}
							>
								{#each targetOptions as o (o.value)}
									<option value={o.value}>{o.label}</option>
								{/each}
							</select>
						</label>
					</header>
					<div class="space-y-3 p-3" aria-live="polite" aria-busy={previewBusy}>
						{#if !trigger?.available}
							<p class="text-sm text-muted">Choose an available trigger to see a preview.</p>
						{:else if previewError}
							<Notice kind="warn" title="Template problem">
								<span class="font-mono text-xs break-words">{previewError.message}</span>
							</Notice>
						{:else if !preview}
							<div class="space-y-2"><div class="skeleton h-5"></div><div class="skeleton h-12"></div></div>
						{:else}
							<Notice kind="info">
								{preview.notice} The names and titles are sample data, not real users.
							</Notice>
							<div class="rounded-md bg-sunken p-3 {previewBusy ? 'opacity-60' : ''}">
								<div class="flex items-start gap-2">
									<div class="mt-0.5"><SeverityMark severity={preview.severity} /></div>
									<div class="min-w-0">
										<p class="text-sm font-medium break-words text-fg">{preview.title}</p>
										<p class="mt-1 text-xs break-words whitespace-pre-line text-muted">{preview.body}</p>
									</div>
								</div>
							</div>
							{#if preview.notes.length}
								<ul class="list-disc space-y-0.5 pl-5 text-xs text-warn">
									{#each preview.notes as n, i (i)}<li><span class="text-muted">{n}</span></li>{/each}
								</ul>
							{/if}
							<details>
								<summary class="cursor-pointer text-xs text-muted">
									{humanize(preview.kind)} payload
								</summary>
								<pre class="mt-1 max-h-64 overflow-auto rounded bg-sunken p-2 font-mono text-[0.6875rem] break-all whitespace-pre-wrap text-muted">{payloadText}</pre>
							</details>
						{/if}
					</div>
				</section>

				{#if trigger?.available}
					<section class="rounded-md border border-line" aria-labelledby="{uid}-fh">
						<header class="border-b border-line px-3 py-2">
							<h3 id="{uid}-fh" class="text-sm font-semibold text-fg">Fields</h3>
							<p class="text-xs text-subtle">Select one to insert it at the cursor of the last template box you used.</p>
						</header>
						<ul class="max-h-64 divide-y divide-line overflow-y-auto">
							{#each trigger.fields as f (f.name)}
								<li class="px-3 py-1.5">
									<button type="button" class="font-mono text-xs text-accent hover:underline" onclick={() => insertField(f)}>
										{`{{.${f.name}}}`}<span class="sr-only"> insert</span>
									</button>
									<span class="ml-1 text-[0.6875rem] text-subtle">{f.type}</span>
									<p class="text-xs text-muted">{f.description}</p>
								</li>
							{/each}
						</ul>
					</section>
					<details class="rounded-md border border-line">
						<summary class="cursor-pointer px-3 py-2 text-sm font-semibold text-fg">Functions</summary>
						<ul class="max-h-56 divide-y divide-line overflow-y-auto border-t border-line">
							{#each notifyData.functions as f (f.name)}
								<li class="px-3 py-1.5">
									{#if f.type === 'func'}
										<button type="button" class="font-mono text-xs text-accent hover:underline" onclick={() => insertFunc(f)}>
											{f.name}<span class="sr-only"> insert</span>
										</button>
									{:else}
										<span class="font-mono text-xs text-fg">{f.name}</span>
									{/if}
									<p class="text-xs text-muted">{f.description}</p>
								</li>
							{/each}
						</ul>
					</details>
				{/if}
			</aside>
		</div>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={busy}>
			{busy ? 'Saving…' : rule ? 'Save rule' : 'Create rule'}
		</button>
	{/snippet}
</Dialog>
