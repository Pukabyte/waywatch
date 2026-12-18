<script lang="ts">
	// Labels and the group of a media user, as small badges.
	import type { LabelRef } from '../../people.ts';
	import { splitLabels } from '../../people.ts';

	interface Props {
		labels: readonly LabelRef[] | undefined;
		class?: string;
	}
	let { labels, class: cls = '' }: Props = $props();
	const sorted = $derived.by(() => {
		const s = splitLabels(labels ?? []);
		return [...s.groups, ...s.labels];
	});
</script>

{#if sorted.length}
	<span class="inline-flex flex-wrap items-center gap-1 {cls}">
		{#each sorted as l (l.id)}
			<span class="badge text-muted" title={l.kind === 'group' ? `Group: ${l.name}` : `Label: ${l.name}`}>
				{#if l.color}<span class="inline-block h-2 w-2 rounded-full" style="background-color: {l.color}" aria-hidden="true"></span>{/if}
				{#if l.kind === 'group'}<span class="sr-only">Group:</span>{:else}<span class="sr-only">Label:</span>{/if}
				{l.name}
			</span>
		{/each}
	</span>
{/if}
