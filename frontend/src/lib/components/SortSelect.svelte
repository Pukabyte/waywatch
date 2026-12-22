<script lang="ts">
	// Sort control for layouts without column headers (phones).
	import type { Sort } from '../sort.ts';
	import { parseSort, sortString } from '../sort.ts';

	interface Props {
		id: string;
		sort: Sort;
		/** [value like "plays_desc", label] */
		options: readonly (readonly [string, string])[];
		onchange: (sort: Sort) => void;
		class?: string;
	}
	let { id, sort, options, onchange, class: cls = 'md:hidden' }: Props = $props();
	const value = $derived(sortString(sort));
</script>

<div class={cls}>
	<label for={id} class="sr-only">Sort by</label>
	<select {id} class="select" {value} onchange={(e) => onchange(parseSort(e.currentTarget.value, value))}>
		{#each options as [v, label] (v)}<option value={v}>{label}</option>{/each}
	</select>
</div>
