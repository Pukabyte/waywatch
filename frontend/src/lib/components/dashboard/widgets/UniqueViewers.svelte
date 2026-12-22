<script lang="ts">
	import { live } from '../../../live.svelte.ts';
	import { formatNumber } from '../../../format.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { settingsOf } from '../../../dashboard/widgets.ts';
	import { fixedServerNote, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import { liveAsOf, sessionsOn, viewerCount } from '../../../dashboard/live-data.ts';
	import TileCard from '../TileCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const sessions = $derived(sessionsOn(widgetServer(s.server)));
	const names = $derived([...new Set(sessions.map((x) => x.user_name).filter(Boolean))].sort((a, b) => a.localeCompare(b)));
</script>

<TileCard id="w-{item.key}" {title} icon="users" loading={!live.loaded} note={fixedServerNote(s.server)}>
	<p class="num truncate text-2xl leading-8 font-semibold text-fg">{formatNumber(viewerCount(sessions))}</p>
	{#if item.size !== 's' && names.length}
		<p class="line-clamp-2 text-xs text-muted">{names.join(', ')}</p>
	{:else}
		<p class="text-xs text-muted">{liveAsOf() || 'watching now'}</p>
	{/if}
</TileCard>
