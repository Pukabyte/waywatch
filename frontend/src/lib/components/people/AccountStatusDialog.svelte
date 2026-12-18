<script lang="ts">
	// Confirms enabling or disabling an account on its media server.
	import { api, errorText } from '../../api.ts';
	import { toast } from '../../toast.svelte.ts';
	import Dialog from '../Dialog.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';

	interface Props {
		open: boolean;
		userId: number;
		userName: string;
		serverName: string;
		/** true = disable the account, false = enable it again. */
		disable: boolean;
		note?: string;
		ondone?: (disabled: boolean) => void;
	}
	let { open = $bindable(), userId, userName, serverName, disable, note, ondone }: Props = $props();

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
			await api.post(`/api/v1/users/${userId}/${disable ? 'disable' : 'enable'}`, { confirm: true });
			toast(disable ? `Disabled ${userName} on ${serverName}.` : `Enabled ${userName} on ${serverName}.`);
			open = false;
			ondone?.(disable);
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog
	bind:open
	title={disable ? `Disable ${userName} on ${serverName}?` : `Enable ${userName} on ${serverName}?`}
	description="This changes the account on the media server itself."
	size="sm"
>
	<div class="space-y-2 text-sm text-muted">
		{#if disable}
			<p>{userName} will not be able to sign in to {serverName} until the account is enabled again. History in Waywatch is kept.</p>
		{:else}
			<p>{userName} will be able to sign in to {serverName} again.</p>
		{/if}
		{#if note}<p class="text-xs">{note}</p>{/if}
		<p class="text-xs text-subtle">The change is recorded in the audit log. Not yet verified against live servers.</p>
	</div>
	{#if error}<Notice kind="bad" class="mt-3" title={error.message} hint={error.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="button" class="btn {disable ? 'btn-danger' : 'btn-primary'}" disabled={busy} onclick={run}>
			<Icon name="power" size={14} />
			{busy ? 'Working…' : disable ? 'Disable account' : 'Enable account'}
		</button>
	{/snippet}
</Dialog>
