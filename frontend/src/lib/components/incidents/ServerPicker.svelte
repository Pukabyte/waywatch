<script lang="ts">
	import { directory } from '../../directory.svelte.ts';

	interface Props {
		selected: number[];
		legend: string;
		help?: string;
	}
	let { selected = $bindable(), legend, help }: Props = $props();

	function toggle(id: number, on: boolean) {
		selected = on ? [...selected.filter((x) => x !== id), id] : selected.filter((x) => x !== id);
	}
</script>

<fieldset>
	<legend class="label">{legend}</legend>
	{#if directory.options.length === 0}
		<p class="text-sm text-muted">No servers are visible to your account.</p>
	{:else}
		<div class="flex flex-wrap gap-x-4 gap-y-1.5">
			{#each directory.options as o (o.id)}
				<label class="flex items-center gap-2 text-sm text-fg">
					<input type="checkbox" class="checkbox" checked={selected.includes(o.id)} onchange={(e) => toggle(o.id, e.currentTarget.checked)} />
					{o.name}
				</label>
			{/each}
		</div>
	{/if}
	{#if help}<p class="help">{help}</p>{/if}
</fieldset>
