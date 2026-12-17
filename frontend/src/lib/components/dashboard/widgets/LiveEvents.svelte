<script lang="ts">
	import { resolve } from '$app/paths';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { settingsOf } from '../../../dashboard/widgets.ts';
	import { fixedServerNote, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import EventFeed from '../../live/EventFeed.svelte';
	import WidgetCard from '../WidgetCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const note = $derived(fixedServerNote(s.server) || 'Since this page was opened.');
</script>

<WidgetCard id="w-{item.key}" {title} {note} href={resolve('activity')} linkLabel="Live Activity">
	<div class="px-pad">
		<EventFeed serverId={widgetServer(s.server)} limit={Number(s.limit)} />
	</div>
</WidgetCard>
