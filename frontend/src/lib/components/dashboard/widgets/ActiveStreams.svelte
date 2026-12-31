<script lang="ts">
	import { live } from '../../../live.svelte.ts';
	import { formatNumber } from '../../../format.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { settingsOf } from '../../../dashboard/widgets.ts';
	import { can } from '../../../session.svelte.ts';
	import type { Concurrency } from '../../../types.ts';
	import { fixedServerNote, minuteCeil, useShared, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import { liveAsOf, sessionsOn } from '../../../dashboard/live-data.ts';
	import Spark from '../../Spark.svelte';
	import TileCard from '../TileCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const sessions = $derived(sessionsOn(widgetServer(s.server)));
	const paused = $derived(sessions.filter((x) => x.state === 'paused').length);

	// The peak of every hour of the last day.
	const day = useShared<Concurrency>(() => {
		if (!can('stats.view')) return null;
		const to = minuteCeil();
		return { path: '/api/v1/stats/concurrency', query: { bucket: 'hour', from: to - 24 * 3_600_000, to, server_id: widgetServer(s.server) } };
	});
	const peaks = $derived((day.data?.points ?? []).map((p) => p.peak));
	const peak = $derived(Math.max(0, sessions.length, ...peaks));
</script>

<TileCard id="w-{item.key}" {title} icon="play" loading={!live.loaded} note={fixedServerNote(s.server)}>
	<p class="num truncate text-3xl leading-9 font-semibold tracking-tight text-fg">{formatNumber(sessions.length)}</p>
	<p class="text-xs text-muted">
		{liveAsOf() || 'right now'}{#if item.size !== 's' && sessions.length}
			{' '}· {formatNumber(sessions.length - paused)} playing, {formatNumber(paused)} paused{/if}{#if peak}{', '}peak {formatNumber(peak)} in 24 hours{/if}
	</p>
	{#if peak && peaks.length > 1}
		<div class="mt-auto pt-2"><Spark values={peaks} label="Most streams at once in each of the last 24 hours, {formatNumber(peak)} at the highest" /></div>
	{/if}
</TileCard>
