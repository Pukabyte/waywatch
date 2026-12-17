<script lang="ts">
	import { resolve } from '$app/paths';
	import { formatNumber, formatPercent, percentOf } from '../../../format.ts';
	import { browserTz, DAY_MS } from '../../../stats.ts';
	import type { StatsSummary } from '../../../types.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { RANGE_DAYS, settingsOf } from '../../../dashboard/widgets.ts';
	import { fixedServerNote, minuteCeil, useShared, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import ErrorState from '../../ErrorState.svelte';
	import WidgetCard from '../WidgetCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const days = $derived(RANGE_DAYS[String(s.range)] ?? 30);
	const summary = useShared<StatsSummary>(() => {
		const to = minuteCeil();
		return {
			path: '/api/v1/stats/summary',
			query: { from: to - days * DAY_MS, to, server_id: widgetServer(s.server), tz: browserTz() }
		};
	});
	const d = $derived(summary.data);
	const parts = $derived(
		d
			? [
					{ key: 'dp', label: 'Direct play', n: d.direct_play, bg: 'bg-m-dp' },
					{ key: 'ds', label: 'Direct stream', n: d.direct_stream, bg: 'bg-m-ds' },
					{ key: 'tc', label: 'Transcode', n: d.transcode, bg: 'bg-m-tc' },
					{ key: 'un', label: 'Unknown', n: d.unknown_method, bg: 'bg-m-unknown' }
				].filter((p) => p.key !== 'un' || p.n > 0)
			: []
	);
	const total = $derived(parts.reduce((n, p) => n + p.n, 0));
	const note = $derived([fixedServerNote(s.server), `Plays in the last ${days} days.`].filter(Boolean).join('. '));
</script>

<WidgetCard id="w-{item.key}" {title} {note} href={resolve('analytics')} linkLabel="Analytics">
	<div class="p-pad pt-3">
		{#if summary.error}
			<ErrorState error={summary.error} what="play statistics" onretry={summary.retry} />
		{:else if !d}
			<div class="space-y-2"><div class="skeleton h-2"></div><div class="skeleton h-12"></div></div>
		{:else if total === 0}
			<p class="py-6 text-center text-sm text-subtle">No plays in this period.</p>
		{:else}
			<div class="flex h-2 overflow-hidden rounded-full bg-raised" aria-hidden="true">
				{#each parts as p (p.key)}
					{#if p.n}<div class={p.bg} style="width: {(p.n / total) * 100}%"></div>{/if}
				{/each}
			</div>
			<dl class="mt-3 grid grid-cols-2 gap-x-3 gap-y-2 {item.size === 's' ? '' : 'sm:grid-cols-4'}">
				{#each parts as p (p.key)}
					<div class="flex min-w-0 flex-col">
						<dt class="order-2 flex items-center gap-1 truncate text-xs text-muted">
							<span class="size-2 shrink-0 rounded-sm {p.bg}" aria-hidden="true"></span>{p.label}
						</dt>
						<dd class="num order-1 text-lg leading-7 font-semibold text-fg">
							{formatPercent(percentOf(p.n, total))}<span class="ml-1 text-xs font-normal text-subtle">{formatNumber(p.n)}</span>
						</dd>
					</div>
				{/each}
			</dl>
		{/if}
	</div>
</WidgetCard>
