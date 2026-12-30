<script lang="ts">
	import { live, sessionBitrate } from '../../../live.svelte.ts';
	import { formatBitrate } from '../../../format.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { settingsOf } from '../../../dashboard/widgets.ts';
	import { fixedServerNote, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import { sessionsOn, totalBitrate } from '../../../dashboard/live-data.ts';
	import TileCard from '../TileCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const sessions = $derived(sessionsOn(widgetServer(s.server)));
	const total = $derived(totalBitrate(sessions));
	const transcoded = $derived(sessions.filter((x) => x.method === 'transcode').reduce((n, x) => n + sessionBitrate(x), 0));
	const unreported = $derived(sessions.filter((x) => !sessionBitrate(x)).length);
</script>

<TileCard
	id="w-{item.key}"
	{title}
	icon="signal"
	loading={!live.loaded}
	unavailable={sessions.length && !total ? 'Servers did not report bitrates' : null}
	note={fixedServerNote(s.server)}
>
	<p class="num truncate text-2xl leading-8 font-semibold text-fg">{formatBitrate(total)}</p>
	<p class="text-xs text-muted">
		estimated from bitrates{#if item.size !== 's' && total}
			{' '}· {formatBitrate(transcoded)} transcoded{/if}{#if unreported}
			{' '}· {unreported} without a bitrate{/if}
	</p>
</TileCard>
