<script lang="ts">
	// A small yes/no confirmation that runs an async action.
	import { errorText } from '../../api.ts';
	import Dialog from '../Dialog.svelte';
	import Notice from '../Notice.svelte';

	interface Props {
		open: boolean;
		title: string;
		body: string;
		confirmLabel: string;
		danger?: boolean;
		action: () => Promise<void>;
	}
	let { open = $bindable(), title, body, confirmLabel, danger = false, action }: Props = $props();
	let busy = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);
	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) error = null;
		wasOpen = open;
	});

	async function run() {
		busy = true;
		error = null;
		try {
			await action();
			open = false;
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog bind:open {title} size="sm">
	<p class="text-sm text-muted">{body}</p>
	{#if error}<Notice kind="bad" class="mt-3" title={error.message} hint={error.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="button" class="btn {danger ? 'btn-danger' : 'btn-primary'}" disabled={busy} onclick={run} data-autofocus>{busy ? 'Working…' : confirmLabel}</button>
	{/snippet}
</Dialog>
