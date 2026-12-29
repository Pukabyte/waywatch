<script lang="ts">
	// Adds media user names to a text list, so nobody has to know the exact
	// spelling. Rules match names, so accounts that share one are one choice.
	import { can } from '../../session.svelte.ts';
	import { addName } from '../../people.ts';
	import { searchUserNames } from '../../pickers.ts';
	import SearchPicker from '../SearchPicker.svelte';

	interface Props {
		id: string;
		/** What the names are added to, for screen readers. */
		list: string;
		value: string;
		onadd: (next: string) => void;
	}
	let { id, list, value, onadd }: Props = $props();
</script>

{#if can('users.view')}
	<div class="mt-1.5">
		<label class="sr-only" for={id}>Find a user to add to “{list}”</label>
		<SearchPicker {id} search={searchUserNames} clearOnPick placeholder="Find a user to add" onchange={(o) => o && onadd(addName(value, o.label))} />
	</div>
{/if}
