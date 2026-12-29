<script lang="ts">
	import type { TopList as TopListT, TopRank } from '../../../types.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { RANGE_DAYS, settingsOf } from '../../../dashboard/widgets.ts';
	import { fixedServerNote, minuteCeil, useShared, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import { DAY_MS } from '../../../stats.ts';
	import TopList from '../../analytics/TopList.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const kind = $derived(s.kind === 'show' ? 'show' : 'movie');
	const rank = $derived(s.rank as TopRank);
	const days = $derived(RANGE_DAYS[String(s.range)] ?? 7);
	const top = useShared<TopListT>(() => {
		const to = minuteCeil();
		return {
			path: '/api/v1/stats/top',
			query: { kind, sort: rank, from: to - days * DAY_MS, to, server_id: widgetServer(s.server), limit: 20 }
		};
	});
	const note = $derived([fixedServerNote(s.server), `By ${rank.replace('_', ' ')} in the last ${days} days.`].filter(Boolean).join('. '));
</script>

<div class="h-full [&>section]:h-full">
	<TopList
		{title}
		{kind}
		{rank}
		{note}
		items={top.data ? top.data.items.slice(0, Number(s.limit)) : null}
		loading={top.loading}
		error={top.error}
		onretry={top.retry}
	/>
</div>
