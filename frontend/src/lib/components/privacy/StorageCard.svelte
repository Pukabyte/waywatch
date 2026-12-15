<script lang="ts">
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import { formatBytes, formatNumber } from '../../format.ts';
	import type { StorageInfo } from '../../privacy.ts';
	import Dialog from '../Dialog.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import Section from '../settings/Section.svelte';

	const info = new Async<StorageInfo>();
	let showAll = $state(false);

	/** Re-reads sizes and row counts (also called after a retention run). */
	export function load() {
		void info.run((signal) => api.get<StorageInfo>('/api/v1/privacy/storage', { signal }), { keep: true });
	}
	onMount(load);

	const tables = $derived(showAll ? (info.data?.tables ?? []) : (info.data?.tables ?? []).slice(0, 8));
	const maxRows = $derived(Math.max(1, ...(info.data?.tables ?? []).map((t) => t.rows)));

	let open = $state(false);
	let busy = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);

	async function compact() {
		busy = true;
		error = null;
		try {
			const res = await api.post<{ before: StorageInfo; after: StorageInfo }>('/api/v1/privacy/storage/compact', {
				confirm: true
			});
			const saved = res.before.database_bytes - res.after.database_bytes;
			toast(saved > 0 ? `Database compacted; ${formatBytes(saved)} returned to the disk.` : 'Database compacted.');
			open = false;
			info.data = res.after;
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}

	const VACUUM_LABEL: Record<string, string> = {
		none: 'Free space is reused for new data; the file does not shrink by itself.',
		full: 'The file shrinks automatically after deletions.',
		incremental: 'Each retention run returns freed space to the disk.'
	};
</script>

<Section title="Storage" description="The Waywatch database and how many rows each table holds.">
	{#snippet actions()}
		<button type="button" class="btn btn-ghost btn-sm" onclick={load} disabled={info.loading}>
			<Icon name="refresh" size={14} /> Refresh
		</button>
		<button
			type="button"
			class="btn btn-sm"
			onclick={() => {
				error = null;
				open = true;
			}}
			disabled={!info.data}
		>
			Compact database…
		</button>
	{/snippet}

	{#if info.error && !info.data}
		<ErrorState error={info.error} what="storage information" onretry={load} />
	{:else if !info.data}
		<div class="space-y-2" aria-label="Loading storage information" role="status">
			<div class="skeleton h-14"></div>
			<div class="skeleton h-32"></div>
		</div>
	{:else}
		{@const s = info.data}
		<dl class="grid grid-cols-2 gap-3 sm:grid-cols-4">
			<div class="rounded-md border border-line px-3 py-2">
				<dt class="eyebrow">Database</dt>
				<dd class="num mt-0.5 text-lg font-semibold text-fg">{formatBytes(s.database_bytes)}</dd>
			</div>
			<div class="rounded-md border border-line px-3 py-2">
				<dt class="eyebrow">Write-ahead log</dt>
				<dd class="num mt-0.5 text-lg font-semibold text-fg">{formatBytes(s.wal_bytes)}</dd>
			</div>
			<div class="rounded-md border border-line px-3 py-2">
				<dt class="eyebrow">Free inside the file</dt>
				<dd class="num mt-0.5 text-lg font-semibold text-fg">{formatBytes(s.free_bytes)}</dd>
			</div>
			<div class="rounded-md border border-line px-3 py-2">
				<dt class="eyebrow">Auto-vacuum</dt>
				<dd class="mt-0.5 text-lg font-semibold text-fg capitalize">{s.auto_vacuum}</dd>
			</div>
		</dl>
		<p class="help">{VACUUM_LABEL[s.auto_vacuum] ?? ''}</p>

		<div class="-mx-pad mt-4 overflow-x-auto">
			<table class="table">
				<caption class="sr-only">Rows per table</caption>
				<thead>
					<tr>
						<th scope="col">Table</th>
						<th scope="col" class="w-1/2"><span class="sr-only">Share</span></th>
						<th scope="col" class="text-right">Rows</th>
					</tr>
				</thead>
				<tbody>
					{#each tables as t (t.name)}
						<tr>
							<td class="font-mono text-xs">{t.name}</td>
							<td>
								<div class="h-1.5 overflow-hidden rounded-full bg-raised" aria-hidden="true">
									<div class="h-full rounded-full bg-accent" style="width: {(t.rows / maxRows) * 100}%"></div>
								</div>
							</td>
							<td class="num text-right">{formatNumber(t.rows)}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		{#if s.tables.length > 8}
			<button type="button" class="btn btn-ghost btn-sm mt-2" onclick={() => (showAll = !showAll)} aria-expanded={showAll}>
				{showAll ? 'Show fewer tables' : `Show all ${s.tables.length} tables`}
			</button>
		{/if}
	{/if}
</Section>

<Dialog bind:open title="Compact the database?" size="sm">
	<div class="space-y-3 text-sm text-muted">
		<p>
			Compacting rewrites the database without its free space
			{#if info.data}({formatBytes(info.data.free_bytes)} now){/if} and switches it to incremental auto-vacuum, so later
			retention runs give freed space back to the disk on their own.
		</p>
		<p>
			While it runs, new history waits to be written. It needs free disk space up to the size of the database. No
			data is removed.
		</p>
	</div>
	{#if error}<Notice kind="bad" class="mt-3" title={error.message} hint={error.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="button" class="btn btn-primary" onclick={compact} disabled={busy} data-autofocus>
			{busy ? 'Compacting…' : 'Compact now'}
		</button>
	{/snippet}
</Dialog>
