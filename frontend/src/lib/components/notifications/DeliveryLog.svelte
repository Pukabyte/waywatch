<script lang="ts">
	// Delivery log, newest first, filterable and paged with an id cursor.
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { directory } from '../../directory.svelte.ts';
	import { formatDateTime } from '../../format.ts';
	import { DELIVERY_STATUSES, reasonLabel, statusLabel, type Delivery } from '../../notifications.ts';
	import { notifyData } from '../../notify-data.svelte.ts';
	import Empty from '../Empty.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import Section from '../settings/Section.svelte';
	import DeliveryStatusBadge from './DeliveryStatusBadge.svelte';

	const PAGE = 50;
	let status = $state('');
	let ruleId = $state('');
	let channelId = $state('');
	let rows = $state<Delivery[]>([]);
	let loading = $state(false);
	let initialError = $state<unknown>(null);
	let moreError = $state<{ message: string; hint: string } | null>(null);
	let done = $state(false);
	let seq = 0;

	async function load(reset = false) {
		const mine = ++seq;
		loading = true;
		moreError = null;
		if (reset) initialError = null;
		try {
			const before = !reset && rows.length ? rows[rows.length - 1].id : undefined;
			const res = await api.get<{ deliveries: Delivery[] }>('/api/v1/notifications/deliveries', {
				query: { status, rule_id: ruleId, channel_id: channelId, before, limit: PAGE }
			});
			if (mine !== seq) return;
			const items = res.deliveries ?? [];
			rows = reset ? items : [...rows, ...items];
			done = items.length < PAGE;
		} catch (err) {
			if (mine !== seq) return;
			if (reset || rows.length === 0) initialError = err;
			else moreError = errorText(err);
		} finally {
			if (mine === seq) loading = false;
		}
	}

	onMount(() => void load(true));

	const filtered = $derived(status !== '' || ruleId !== '' || channelId !== '');

	function channelLabel(d: Delivery): string {
		const name = d.channel_name || (d.channel_id ? notifyData.channelName(d.channel_id) : 'Deleted channel');
		return `${name} · ${notifyData.kindName(d.channel_kind)}`;
	}

	function ruleLabel(d: Delivery): string {
		if (d.test) return 'Test message';
		if (d.rule_id == null) return 'Deleted rule';
		return notifyData.ruleName(d.rule_id);
	}
</script>

<Section title="Delivery log" description="Every notification decision, newest first. Kept for 30 days.">
	{#snippet actions()}
		<button type="button" class="btn btn-sm" onclick={() => load(true)} disabled={loading}>
			<Icon name="refresh" size={14} /> Refresh
		</button>
	{/snippet}

	<form class="mb-4 flex flex-wrap items-end gap-3" onsubmit={(e) => e.preventDefault()} aria-label="Filter deliveries">
		<div>
			<label class="label" for="dl-status">Status</label>
			<select id="dl-status" class="select w-auto min-w-36" bind:value={status} onchange={() => load(true)}>
				<option value="">Any status</option>
				{#each DELIVERY_STATUSES as s (s)}<option value={s}>{statusLabel(s)}</option>{/each}
			</select>
		</div>
		<div>
			<label class="label" for="dl-rule">Rule</label>
			<select id="dl-rule" class="select w-auto min-w-40 max-w-[16rem]" bind:value={ruleId} onchange={() => load(true)}>
				<option value="">Any rule</option>
				{#each notifyData.rules.data ?? [] as r (r.id)}<option value={String(r.id)}>{r.name}</option>{/each}
			</select>
		</div>
		<div>
			<label class="label" for="dl-channel">Channel</label>
			<select id="dl-channel" class="select w-auto min-w-40 max-w-[16rem]" bind:value={channelId} onchange={() => load(true)}>
				<option value="">Any channel</option>
				{#each notifyData.channels.data ?? [] as c (c.id)}<option value={String(c.id)}>{c.name}</option>{/each}
			</select>
		</div>
		{#if filtered}
			<button
				type="button"
				class="btn btn-ghost btn-sm"
				onclick={() => {
					status = '';
					ruleId = '';
					channelId = '';
					void load(true);
				}}
			>
				<Icon name="close" size={14} /> Clear filters
			</button>
		{/if}
	</form>

	{#if initialError}
		<ErrorState error={initialError} what="the delivery log" onretry={() => load(true)} />
	{:else if loading && rows.length === 0}
		<div class="space-y-2"><div class="skeleton h-8"></div><div class="skeleton h-8"></div><div class="skeleton h-8"></div></div>
	{:else if rows.length === 0}
		<Empty icon="send" title={filtered ? 'No deliveries match these filters' : 'No deliveries yet'}>
			{filtered ? 'Try other filters.' : 'Deliveries appear here when a rule fires or a test message is sent.'}
		</Empty>
	{:else}
		<div class="-mx-pad overflow-x-auto" aria-busy={loading}>
			<table class="table">
				<thead>
					<tr>
						<th scope="col">Time</th>
						<th scope="col">Status</th>
						<th scope="col">Message</th>
						<th scope="col">Rule</th>
						<th scope="col">Channel</th>
						<th scope="col" class="text-right">Attempts</th>
					</tr>
				</thead>
				<tbody>
					{#each rows as d (d.id)}
						<tr class="align-top">
							<td class="num whitespace-nowrap text-muted">{formatDateTime(d.ts)}</td>
							<td class="whitespace-nowrap">
								<DeliveryStatusBadge status={d.status} />
							</td>
							<td class="min-w-[16rem]">
								<p class="break-words text-fg">{d.title || notifyData.triggerName(d.trigger)}</p>
								<p class="mt-0.5 flex flex-wrap items-center gap-1 text-xs text-subtle">
									{notifyData.triggerName(d.trigger)}
									{#if d.server_id}· {directory.name(d.server_id)}{/if}
									{#if d.test}<span class="badge text-muted">Test</span>{/if}
									{#if d.escalation}<span class="badge text-warn">Escalation</span>{/if}
								</p>
								{#if d.reason}
									<p class="mt-1 text-xs text-muted"><span class="font-medium">Reason:</span> {reasonLabel(d.reason)}</p>
								{/if}
								{#if d.last_error}
									<p class="mt-1 text-xs break-words {d.status === 'failed' ? 'text-bad' : 'text-muted'}">
										<span class="font-medium">{d.status === 'failed' ? 'Error:' : d.status === 'sent' ? 'Note:' : 'Last error:'}</span>
										<span class="font-mono">{d.last_error}</span>
									</p>
								{/if}
							</td>
							<td class="text-xs text-muted">{ruleLabel(d)}</td>
							<td class="text-xs text-muted">{channelLabel(d)}</td>
							<td class="num text-right text-muted">{d.attempts}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		{#if moreError}<Notice kind="bad" class="mt-3" title={moreError.message} hint={moreError.hint} />{/if}
		<div class="mt-3 flex justify-center">
			{#if done}
				<p class="text-xs text-subtle">End of the delivery log.</p>
			{:else}
				<button type="button" class="btn btn-sm" onclick={() => load(false)} disabled={loading}>
					{loading ? 'Loading…' : 'Load older'}
				</button>
			{/if}
		</div>
	{/if}
</Section>
