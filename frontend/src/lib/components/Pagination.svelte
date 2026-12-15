<script lang="ts">
	import { formatNumber } from '../format.ts';
	import Icon from './Icon.svelte';

	interface Props {
		total: number;
		limit: number;
		offset: number;
		onchange: (offset: number) => void;
	}
	let { total, limit, offset, onchange }: Props = $props();
	const page = $derived(Math.floor(offset / limit) + 1);
	const pages = $derived(Math.max(1, Math.ceil(total / limit)));
</script>

<nav class="flex flex-wrap items-center justify-between gap-2 text-sm text-muted" aria-label="Pagination">
	<p class="num">
		{#if total === 0}
			No results
		{:else}
			{formatNumber(offset + 1)}–{formatNumber(Math.min(offset + limit, total))} of {formatNumber(total)}
		{/if}
	</p>
	<div class="flex items-center gap-1">
		<button type="button" class="btn btn-sm" disabled={page <= 1} onclick={() => onchange(Math.max(0, offset - limit))}>
			<Icon name="chevron-left" size={14} /> Previous
		</button>
		<span class="num px-2 text-xs">Page {page} of {pages}</span>
		<button type="button" class="btn btn-sm" disabled={page >= pages} onclick={() => onchange(offset + limit)}>
			Next <Icon name="chevron-right" size={14} />
		</button>
	</div>
</nav>
