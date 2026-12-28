<script lang="ts">
	// A media user's name, linked to their profile when Waywatch knows the
	// account and the signed-in account may see users, and the profile they
	// watch from on servers that have profiles inside an account.
	import { resolve } from '$app/paths';
	import { can } from '../../session.svelte.ts';

	interface Props {
		/** Waywatch's own id of the account; none for users it never stored. */
		id: number | null | undefined;
		name: string;
		profile?: string;
		class?: string;
	}
	let { id, name, profile = '', class: cls = '' }: Props = $props();
</script>

{#if id && can('users.view')}<a class="{cls} hover:underline" href={resolve(`users/${id}`)} title="Open {name}’s profile" onclick={(e) => e.stopPropagation()}>{name}</a>{:else}<span class={cls}>{name}</span>{/if}{#if profile}<span class="text-muted" title="Profile {profile}">&nbsp;({profile})</span>{/if}
