<script lang="ts">
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { formatDateTime } from '../../format.ts';
	import type { AuditEntry } from '../../types.ts';
	import Empty from '../Empty.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import Section from './Section.svelte';

	const PAGE = 50;
	let entries = $state<AuditEntry[]>([]);
	let loading = $state(false);
	let initialError = $state<unknown>(null);
	let moreError = $state<{ message: string; hint: string } | null>(null);
	let done = $state(false);

	async function load(reset = false) {
		loading = true;
		moreError = null;
		if (reset) initialError = null;
		try {
			const before = !reset && entries.length ? entries[entries.length - 1].id : undefined;
			const res = await api.get<{ entries: AuditEntry[] }>('/api/v1/audit', {
				query: { limit: PAGE, before }
			});
			const items = res.entries ?? [];
			entries = reset ? items : [...entries, ...items];
			done = items.length < PAGE;
		} catch (err) {
			if (reset || entries.length === 0) initialError = err;
			else moreError = errorText(err);
		} finally {
			loading = false;
		}
	}

	onMount(() => void load(true));

	function details(d: AuditEntry['details']): string {
		if (!d || (typeof d === 'object' && Object.keys(d).length === 0)) return '';
		return JSON.stringify(d);
	}
</script>

<Section title="Audit log" description="Administrative actions, newest first.">
	{#snippet actions()}
		<button type="button" class="btn btn-sm" onclick={() => load(true)} disabled={loading}>
			<Icon name="refresh" size={14} /> Refresh
		</button>
	{/snippet}

	{#if initialError}
		<ErrorState error={initialError} what="the audit log" onretry={() => load(true)} />
	{:else if loading && entries.length === 0}
		<div class="space-y-2"><div class="skeleton h-8"></div><div class="skeleton h-8"></div><div class="skeleton h-8"></div></div>
	{:else if entries.length === 0}
		<Empty icon="shield" title="No audit entries yet" />
	{:else}
		<div class="-mx-pad overflow-x-auto">
			<table class="table">
				<thead>
					<tr>
						<th scope="col">Time</th>
						<th scope="col">Actor</th>
						<th scope="col">Action</th>
						<th scope="col">Target</th>
						<th scope="col">IP</th>
						<th scope="col">Details</th>
					</tr>
				</thead>
				<tbody>
					{#each entries as e (e.id)}
						{@const d = details(e.details)}
						<tr>
							<td class="num whitespace-nowrap text-muted">{formatDateTime(e.ts)}</td>
							<td class="font-medium">{e.actor || '—'}</td>
							<td><span class="font-mono text-xs">{e.action}</span></td>
							<td class="max-w-[14rem] truncate" title={e.target}>{e.target || '—'}</td>
							<td class="font-mono text-xs whitespace-nowrap text-muted">{e.ip || '—'}</td>
							<td class="max-w-sm">
								{#if d}
									<details>
										<summary class="cursor-pointer text-xs text-muted">Show</summary>
										<pre class="mt-1 max-h-40 overflow-auto rounded bg-sunken p-2 font-mono text-[0.6875rem] whitespace-pre-wrap break-all text-muted">{d}</pre>
									</details>
								{:else}
									<span class="text-subtle">—</span>
								{/if}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		{#if moreError}<Notice kind="bad" class="mt-3" title={moreError.message} hint={moreError.hint} />{/if}
		<div class="mt-3 flex justify-center">
			{#if done}
				<p class="text-xs text-subtle">End of the audit log.</p>
			{:else}
				<button type="button" class="btn btn-sm" onclick={() => load(false)} disabled={loading}>
					{loading ? 'Loading…' : 'Load more'}
				</button>
			{/if}
		</div>
	{/if}
</Section>
