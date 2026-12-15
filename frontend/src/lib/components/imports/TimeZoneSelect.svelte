<script lang="ts">
	// IANA time zone picker for sources that store local times.
	import { timeZones } from '../../imports.ts';

	interface Props {
		id: string;
		value: string;
		label?: string;
	}
	let { id, value = $bindable(), label = 'Time zone of the media server host' }: Props = $props();
	const zones = timeZones();
</script>

<label class="label" for={id}>{label}</label>
<input id={id} class="input" list="{id}-list" bind:value autocomplete="off" spellcheck="false" aria-describedby="{id}-help" />
<datalist id="{id}-list">
	{#each zones as z (z)}<option value={z}></option>{/each}
</datalist>
<p id="{id}-help" class="mt-1 text-xs text-subtle">This source stores local times without a zone; they are converted to UTC with this zone.</p>
