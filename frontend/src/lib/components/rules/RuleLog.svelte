<script lang="ts">
	// Rule activity log, newest first, filterable and paged with an id cursor.
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { directory } from '../../directory.svelte.ts';
	import { formatDateTime, formatDuration } from '../../format.ts';
	import { LOG_STATUSES, logStatusLabel, type AutomatedRule, type LogEntry } from '../../rules.ts';
	import Empty from '../Empty.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import Section from '../settings/Section.svelte';
	import ActionResults from './ActionResults.svelte';
	import MatchSessions from './MatchSessions.svelte';

	let { rules }: { rules: AutomatedRule[] } = $props();

	const PAGE = 50;
	let status = $state('');
	let ruleId = $state('');
	let rows = $state<LogEntry[]>([]);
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
			const res = await api.get<{ entries: LogEntry[] }>('/api/v1/rules/log', {
				query: { status, rule_id: ruleId, before, limit: PAGE }
			});
			if (mine !== seq) return;
			const items = res.entries ?? [];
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

	const filtered = $derived(status !== '' || ruleId !== '');

	const statusTone: Record<string, string> = {
		triggered: 'text-warn',
		dry_run: 'text-info',
		cooldown: 'text-subtle'
	};
</script>

<Section
	title="Activity log"
	description="Every time a rule matched, what it did or would have done, and why anything was skipped. Kept for 30 days, at most 20,000 entries."
>
	{#snippet actions()}
		<button type="button" class="btn btn-sm" onclick={() => load(true)} disabled={loading}>
			<Icon name="refresh" size={14} /> Refresh
		</button>
	{/snippet}

	<form class="mb-4 flex flex-wrap items-end gap-3" onsubmit={(e) => e.preventDefault()} aria-label="Filter rule activity">
		<div>
			<label class="label" for="rl-status">Status</label>
			<select id="rl-status" class="select w-auto min-w-36" bind:value={status} onchange={() => load(true)}>
				<option value="">Any status</option>
				{#each LOG_STATUSES as s (s)}<option value={s}>{logStatusLabel(s)}</option>{/each}
			</select>
		</div>
		<div>
			<label class="label" for="rl-rule">Rule</label>
			<select id="rl-rule" class="select w-auto max-w-[16rem] min-w-40" bind:value={ruleId} onchange={() => load(true)}>
				<option value="">Any rule</option>
				{#each rules as r (r.id)}<option value={String(r.id)}>{r.name}</option>{/each}
			</select>
		</div>
		{#if filtered}
			<button
				type="button"
				class="btn btn-ghost btn-sm"
				onclick={() => {
					status = '';
					ruleId = '';
					void load(true);
				}}
			>
				<Icon name="close" size={14} /> Clear filters
			</button>
		{/if}
	</form>

	{#if initialError}
		<ErrorState error={initialError} what="the rule activity log" onretry={() => load(true)} />
	{:else if loading && rows.length === 0}
		<div class="space-y-2"><div class="skeleton h-8"></div><div class="skeleton h-8"></div><div class="skeleton h-8"></div></div>
	{:else if rows.length === 0}
		<Empty icon="zap" title={filtered ? 'No activity matches these filters' : 'No rule activity yet'}>
			{filtered ? 'Try other filters.' : 'Entries appear here when an enabled rule matches.'}
		</Empty>
	{:else}
		<div class="-mx-pad overflow-x-auto" aria-busy={loading}>
			<table class="table">
				<thead>
					<tr>
						<th scope="col">Time</th>
						<th scope="col">Status</th>
						<th scope="col">Match</th>
						<th scope="col">Rule</th>
						<th scope="col">Actions</th>
					</tr>
				</thead>
				<tbody>
					{#each rows as e (e.id)}
						<tr class="align-top">
							<td class="num whitespace-nowrap text-muted">{formatDateTime(e.ts)}</td>
							<td class="whitespace-nowrap">
								<span class="badge {statusTone[e.status] ?? 'text-muted'}">{logStatusLabel(e.status)}</span>
							</td>
							<td class="min-w-[16rem]">
								<p class="break-words text-fg">{e.subject}</p>
								<p class="mt-0.5 text-xs text-muted">
									{e.summary}{#if e.server_id}<span> · {directory.name(e.server_id)}</span>{/if}{#if e.details.held_seconds}<span>
											· held {formatDuration(e.details.held_seconds * 1000)}</span
										>{/if}
								</p>
								<MatchSessions sessions={e.details.sessions ?? []} />
							</td>
							<td class="text-xs text-muted">
								{e.rule_name}{#if e.rule_id == null}<span class="block text-subtle">Deleted</span>{/if}
							</td>
							<td class="min-w-[14rem]"><ActionResults actions={e.actions ?? []} /></td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		{#if moreError}<Notice kind="bad" class="mt-3" title={moreError.message} hint={moreError.hint} />{/if}
		<div class="mt-3 flex justify-center">
			{#if done}
				<p class="text-xs text-subtle">End of the activity log.</p>
			{:else}
				<button type="button" class="btn btn-sm" onclick={() => load(false)} disabled={loading}>
					{loading ? 'Loading…' : 'Load older'}
				</button>
			{/if}
		</div>
	{/if}
</Section>
