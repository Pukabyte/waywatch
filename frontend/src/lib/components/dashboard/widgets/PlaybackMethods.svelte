<script lang="ts">
	import { live } from '../../../live.svelte.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { settingsOf } from '../../../dashboard/widgets.ts';
	import { fixedServerNote, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import { sessionsOn } from '../../../dashboard/live-data.ts';
	import TileCard from '../TileCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const sessions = $derived(sessionsOn(widgetServer(s.server)));
	const METHODS = [
		['direct_play', 'Direct play', 'text-m-dp', 'bg-m-dp'],
		['direct_stream', 'Direct stream', 'text-m-ds', 'bg-m-ds'],
		['transcode', 'Transcode', 'text-m-tc', 'bg-m-tc']
	] as const;
	const counts = $derived(METHODS.map(([m]) => sessions.filter((x) => x.method === m).length));
	const known = $derived(counts.reduce((a, b) => a + b, 0));
</script>

<TileCard id="w-{item.key}" {title} icon="film" loading={!live.loaded} note={fixedServerNote(s.server)}>
	<dl class="grid grid-cols-3 gap-2">
		{#each METHODS as [m, label, cls], i (m)}
			<div class="flex min-w-0 flex-col">
				<dt class="order-2 flex items-start gap-1 text-xs leading-4 text-muted">
					<span class="mt-1 size-2 shrink-0 rounded-full bg-current {cls}" aria-hidden="true"></span>{label}
				</dt>
				<dd class="num order-1 text-3xl leading-9 font-semibold tracking-tight text-fg">{counts[i]}</dd>
			</div>
		{/each}
	</dl>
	{#if known > 0}
		<div class="mt-auto flex h-1.5 gap-0.5 overflow-hidden rounded-full bg-raised" aria-hidden="true">
			{#each METHODS as [m, , , bg], i (m)}
				{#if counts[i]}<div class={bg} style="width: {(counts[i] / known) * 100}%"></div>{/if}
			{/each}
		</div>
	{/if}
</TileCard>
