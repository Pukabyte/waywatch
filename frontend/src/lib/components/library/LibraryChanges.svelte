<script lang="ts">
	// Additions, removals and restorations found by the library sync.
	import { untrack } from 'svelte';
	import { api } from '../../api.ts';
	import { scope } from '../../directory.svelte.ts';
	import { formatDateTime } from '../../format.ts';
	import { ITEM_TYPE_LABELS, itemLabel, type Change } from '../../library.ts';
	import ErrorState from '../ErrorState.svelte';

	const LIMIT = 50;
	let kind = $state<'' | 'added' | 'removed' | 'restored'>('');
	let rows = $state<Change[]>([]);
	let error = $state<unknown>(null);
	let loading = $state(false);
	let more = $state(false);
	let ctrl: AbortController | null = null;

	async function load(append: boolean) {
		ctrl?.abort();
		const c = new AbortController();
		ctrl = c;
		loading = true;
		try {
			const before = append && rows.length > 0 ? rows[rows.length - 1].id : undefined;
			const got = await api.get<Change[]>('/api/v1/library/changes', {
				query: { server_id: scope.serverId, kind, before, limit: LIMIT },
				signal: c.signal
			});
			if (c.signal.aborted) return;
			rows = append ? [...rows, ...got] : got;
			more = got.length === LIMIT;
			error = null;
		} catch (err) {
			if (!c.signal.aborted) error = err;
		} finally {
			if (ctrl === c) loading = false;
		}
	}
	$effect(() => {
		void scope.serverId;
		void kind;
		untrack(() => load(false));
	});
	const KIND: Record<Change['kind'], { label: string; cls: string }> = {
		added: { label: 'Added', cls: 'badge text-ok' },
		removed: { label: 'Removed', cls: 'badge text-bad' },
		restored: { label: 'Restored', cls: 'badge text-info' }
	};
</script>

<section class="card" aria-labelledby="lib-changes-h">
	<header class="flex flex-wrap items-end justify-between gap-3 px-pad pt-pad">
		<div>
			<h2 id="lib-changes-h" class="text-sm font-semibold">Changes</h2>
			<p class="mt-0.5 text-xs text-subtle">
				Found by library syncs after the first. An item counts as removed once two complete syncs in a row did not list it.
			</p>
		</div>
		<label class="flex flex-col gap-1 text-xs text-muted">
			Show
			<select class="select" bind:value={kind}>
				<option value="">All changes</option>
				<option value="added">Additions</option>
				<option value="removed">Removals</option>
				<option value="restored">Restorations</option>
			</select>
		</label>
	</header>
	{#if error}
		<div class="p-pad"><ErrorState {error} what="library changes" onretry={() => load(false)} /></div>
	{:else if rows.length === 0 && loading}
		<div class="space-y-2 p-pad" aria-hidden="true">{#each [0, 1, 2] as i (i)}<div class="skeleton h-6"></div>{/each}</div>
	{:else if rows.length === 0}
		<p class="p-pad text-sm text-muted">No changes recorded yet.</p>
	{:else}
		<ul class="divide-y divide-line px-pad pt-2">
			{#each rows as c (c.id)}
				<li class="flex flex-wrap items-baseline gap-x-3 gap-y-1 py-2 text-sm">
					<span class={KIND[c.kind].cls}>{KIND[c.kind].label}</span>
					<span class="min-w-0 flex-1 text-fg">{itemLabel(c)}</span>
					<span class="text-xs text-muted">
						{ITEM_TYPE_LABELS[c.type] ?? c.type} · {c.library_name || c.server_name} · {formatDateTime(c.at)}
					</span>
				</li>
			{/each}
		</ul>
		<div class="p-pad">
			{#if more}
				<button type="button" class="btn btn-sm" disabled={loading} onclick={() => load(true)}>Load more</button>
			{/if}
		</div>
	{/if}
</section>
