<script lang="ts">
	// Badges of the chosen badge pack for a stream or file. Nothing is shown
	// without a pack.
	import { badgeKey, badgesFor, lookUpBadges, type QualityFacts } from '../badges.svelte.ts';
	import PackBadge from './PackBadge.svelte';

	let { class: cls = '', ...facts }: QualityFacts & { class?: string } = $props();
	const key = $derived(badgeKey(facts));
	const items = $derived(badgesFor(key));
	$effect(() => void lookUpBadges(key));
</script>

{#if items.length}
	<ul class="flex flex-wrap gap-1 {cls}" aria-label="Quality">
		{#each items as b, i (i)}<li class="flex"><PackBadge badge={b} /></li>{/each}
	</ul>
{/if}
