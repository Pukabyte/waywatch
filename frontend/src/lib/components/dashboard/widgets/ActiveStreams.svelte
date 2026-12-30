<script lang="ts">
	import { live } from '../../../live.svelte.ts';
	import { formatNumber } from '../../../format.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { settingsOf } from '../../../dashboard/widgets.ts';
	import { fixedServerNote, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import { liveAsOf, sessionsOn } from '../../../dashboard/live-data.ts';
	import TileCard from '../TileCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const sessions = $derived(sessionsOn(widgetServer(s.server)));
	const paused = $derived(sessions.filter((x) => x.state === 'paused').length);
</script>

<TileCard id="w-{item.key}" {title} icon="play" loading={!live.loaded} note={fixedServerNote(s.server)}>
	<p class="num truncate text-2xl leading-8 font-semibold text-fg">{formatNumber(sessions.length)}</p>
	<p class="text-xs text-muted">
		{liveAsOf() || 'right now'}{#if item.size !== 's' && sessions.length}
			{' '}· {formatNumber(sessions.length - paused)} playing, {formatNumber(paused)} paused{/if}
	</p>
</TileCard>
