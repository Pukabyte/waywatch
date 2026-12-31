<script lang="ts">
	// Users ranked by plays, each name leading to that user's profile.
	import type { BreakdownItem } from '../../types.ts';
	import { formatHours, formatNumber, plural } from '../../format.ts';
	import UserLink from './UserLink.svelte';

	let { rows }: { rows: BreakdownItem[] } = $props();
	const max = $derived(rows.reduce((m, r) => Math.max(m, r.plays), 0));
</script>

<ol class="space-y-2">
	{#each rows as r, i (r.key)}
		<li class="min-w-0">
			<div class="flex items-baseline gap-2 text-sm">
				<span class="num w-5 shrink-0 text-right text-xs text-subtle">{i + 1}</span>
				<span class="min-w-0 flex-1 truncate"><UserLink id={Number(r.key)} name={r.label || r.key || 'Unknown'} class="font-medium text-fg" /></span>
				<span class="num shrink-0 text-fg">{formatNumber(r.plays)}<span class="sr-only"> plays</span></span>
			</div>
			<div class="ml-7 flex items-center gap-2">
				<div class="h-1 flex-1 overflow-hidden rounded-full bg-raised" aria-hidden="true">
					<div class="h-full bg-accent" style="width: {max ? (r.plays / max) * 100 : 0}%"></div>
				</div>
				<span class="num shrink-0 text-xs text-muted">{formatHours(r.watched_ms)}</span>
			</div>
			<span class="sr-only">{plural(r.plays, 'play')}, {formatHours(r.watched_ms)} watched</span>
		</li>
	{/each}
</ol>
