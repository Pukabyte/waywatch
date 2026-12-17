<script lang="ts">
	import { resolve } from '$app/paths';
	import { formatHours, formatNumber, plural } from '../../../format.ts';
	import { browserTz, DAY_MS } from '../../../stats.ts';
	import type { Breakdown } from '../../../types.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { RANGE_DAYS, settingsOf } from '../../../dashboard/widgets.ts';
	import { fixedServerNote, minuteCeil, useShared, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import ErrorState from '../../ErrorState.svelte';
	import WidgetCard from '../WidgetCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const days = $derived(RANGE_DAYS[String(s.range)] ?? 30);
	const users = useShared<Breakdown>(() => {
		const to = minuteCeil();
		return {
			path: '/api/v1/stats/breakdown',
			query: { dimension: 'user', from: to - days * DAY_MS, to, server_id: widgetServer(s.server), tz: browserTz(), limit: 20 }
		};
	});
	const rows = $derived((users.data?.items ?? []).slice(0, Number(s.limit)));
	const max = $derived(rows.reduce((m, r) => Math.max(m, r.plays), 0));
	const note = $derived([fixedServerNote(s.server), `By plays in the last ${days} days.`].filter(Boolean).join('. '));
</script>

<WidgetCard id="w-{item.key}" {title} {note} href={resolve('analytics')} linkLabel="Analytics">
	<div class="p-pad pt-3">
		{#if users.error}
			<ErrorState error={users.error} what="top users" onretry={users.retry} />
		{:else if !users.data}
			<div class="space-y-2">{#each [0, 1, 2, 3, 4] as i (i)}<div class="skeleton h-7"></div>{/each}</div>
		{:else if rows.length === 0}
			<p class="py-6 text-center text-sm text-subtle">Nobody watched anything in this period.</p>
		{:else}
			<ol class="space-y-2">
				{#each rows as r, i (r.key)}
					<li class="min-w-0">
						<div class="flex items-baseline gap-2 text-sm">
							<span class="num w-5 shrink-0 text-right text-xs text-subtle">{i + 1}</span>
							<span class="min-w-0 flex-1 truncate font-medium text-fg">{r.label || r.key || 'Unknown'}</span>
							<span class="num shrink-0 text-fg">{formatNumber(r.plays)}<span class="sr-only"> plays</span></span>
						</div>
						<div class="ml-7 flex items-center gap-2">
							<div class="h-1 flex-1 overflow-hidden rounded-full bg-raised" aria-hidden="true">
								<div class="h-full bg-m-dp" style="width: {max ? (r.plays / max) * 100 : 0}%"></div>
							</div>
							<span class="num shrink-0 text-xs text-muted">{formatHours(r.watched_ms)}</span>
						</div>
						<span class="sr-only">{plural(r.plays, 'play')}, {formatHours(r.watched_ms)} watched</span>
					</li>
				{/each}
			</ol>
		{/if}
	</div>
</WidgetCard>
