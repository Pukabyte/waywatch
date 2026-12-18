<script lang="ts">
	// Duplicate candidates within each server. Nothing is merged or deleted.
	import { untrack } from 'svelte';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { scope } from '../../directory.svelte.ts';
	import { formatBytes } from '../../format.ts';
	import { bucketLabel, itemLabel, MATCH_LABELS, type DuplicateResult } from '../../library.ts';
	import ErrorState from '../ErrorState.svelte';
	import Notice from '../Notice.svelte';

	const dup = new Async<DuplicateResult>();
	function load() {
		void dup.run(
			(signal) => api.get<DuplicateResult>('/api/v1/library/duplicates', { query: { server_id: scope.serverId }, signal }),
			{ keep: true }
		);
	}
	$effect(() => {
		void scope.serverId;
		untrack(load);
	});
</script>

<div class="space-y-gutter">
	<Notice kind="info">
		Candidates only: movies sharing an IMDb, TMDb or TVDb id or the same title and year, and episodes with the same series,
		season and episode number on one server. Different cuts or editions match too, and versions a server already groups into
		one item are not listed. Waywatch never deletes or merges media.
	</Notice>
	{#if dup.error}
		<ErrorState error={dup.error} what="duplicate candidates" onretry={load} />
	{:else if !dup.data}
		<div class="card space-y-2 p-pad" aria-hidden="true">{#each [0, 1, 2] as i (i)}<div class="skeleton h-8"></div>{/each}</div>
	{:else if dup.data.groups.length === 0}
		<div class="card"><p class="p-pad text-sm text-muted">No duplicate candidates among the tracked items.</p></div>
	{:else}
		{#if dup.data.truncated}<p class="text-sm text-muted">Showing the first {dup.data.groups.length} groups.</p>{/if}
		<ul class="space-y-3">
			{#each dup.data.groups as g (g.server_id + ':' + g.match + ':' + g.key)}
				<li class="card p-pad">
					<p class="flex flex-wrap items-baseline gap-2 text-sm">
						<span class="font-medium text-fg">{g.items[0] ? itemLabel(g.items[0]) : g.key}</span>
						<span class="badge text-muted">{MATCH_LABELS[g.match]}</span>
						<span class="text-xs text-muted">{g.items[0]?.server_name} · {formatBytes(g.size_bytes)} together</span>
					</p>
					<ul class="mt-2 space-y-1 text-sm text-muted">
						{#each g.items as it (it.id)}
							<li>
								{it.library_name || 'Unknown library'}: {itemLabel(it)} ·
								{[it.resolution, bucketLabel(it.video_codec, 'codec'), bucketLabel(it.container, 'container')]
									.filter((x) => x && x !== 'Not reported')
									.join(' · ') || 'format not reported'} ·
								{it.size_bytes == null ? 'size not reported' : formatBytes(it.size_bytes)}
							</li>
						{/each}
					</ul>
				</li>
			{/each}
		</ul>
	{/if}
</div>
