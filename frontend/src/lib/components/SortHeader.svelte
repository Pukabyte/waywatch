<script lang="ts">
	// A table column header that sorts by its column.
	import type { Snippet } from 'svelte';
	import type { Sort, SortDir } from '../sort.ts';
	import Icon from './Icon.svelte';

	interface Props {
		key: string;
		sort: Sort;
		onsort: (key: string, first: SortDir) => void;
		/** Direction of the first click: numbers and dates start high, names start at A. */
		first?: SortDir;
		/** Right-aligned, for numeric columns. */
		num?: boolean;
		class?: string;
		children: Snippet;
	}
	let { key, sort, onsort, first, num = false, class: cls = '', children }: Props = $props();
	const active = $derived(sort.key === key);
	const start = $derived(first ?? (num ? 'desc' : 'asc'));
</script>

<th scope="col" class="{num ? 'text-right' : ''} {cls}" aria-sort={active ? (sort.dir === 'asc' ? 'ascending' : 'descending') : undefined}>
	<button type="button" class="sort-btn {num ? 'flex-row-reverse' : ''}" data-active={active || undefined} onclick={() => onsort(key, start)}>
		{@render children()}
		<Icon name={!active ? 'sort' : sort.dir === 'asc' ? 'arrow-up' : 'arrow-down'} size={12} class="sort-arrow" />
	</button>
</th>
