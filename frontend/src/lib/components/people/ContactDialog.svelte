<script lang="ts">
	// The email address and WHMCS client of one account.
	import { api, errorText } from '../../api.ts';
	import { toast } from '../../toast.svelte.ts';
	import { parseClientId, type UserEmail } from '../../people.ts';
	import Dialog from '../Dialog.svelte';
	import Notice from '../Notice.svelte';

	interface Props {
		open: boolean;
		userId: number;
		userName: string;
		email: UserEmail | null;
		clientId: number | null;
		/** WHMCS is set up, so a client ID can be entered. */
		whmcs: boolean;
		/** Client IDs of every account of the same person, this one included; empty when they cannot be changed together. */
		linkedClients: (number | null)[];
		onsaved?: () => void;
	}
	let { open = $bindable(), userId, userName, email, clientId, whmcs, linkedClients, onsaved }: Props = $props();

	let address = $state('');
	let client = $state('');
	let allLinked = $state(true);
	let busy = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);

	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			address = email?.address ?? '';
			client = clientId === null ? '' : String(clientId);
			// Accounts that differ on purpose are not changed unless asked.
			allLinked = linkedClients.every((c) => c === clientId);
			error = null;
		}
		wasOpen = open;
	});

	const parsed = $derived(parseClientId(client));
	const clientError = $derived(parsed === undefined ? 'Enter the number WHMCS shows for the client.' : '');

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy || (whmcs && parsed === undefined)) return;
		busy = true;
		error = null;
		try {
			if (address.trim() !== (email?.address ?? '')) {
				await api.put(`/api/v1/users/${userId}/email`, { email: address.trim() });
			}
			const all = allLinked && linkedClients.length > 1;
			if (whmcs && (parsed !== clientId || (all && linkedClients.some((c) => c !== parsed)))) {
				await api.put(`/api/v1/users/${userId}/whmcs`, { client_id: parsed, all_linked: all });
			}
			toast(`Saved the contact details of ${userName}.`);
			open = false;
			onsaved?.();
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog bind:open title="Contact details for {userName}" size="sm">
	<form id="contact-form" class="space-y-4" onsubmit={save} novalidate>
		<div>
			<label class="label" for="cd-email">Email address</label>
			<input id="cd-email" class="input" type="email" autocomplete="off" maxlength="254" bind:value={address} aria-describedby="cd-email-h" />
			<p id="cd-email-h" class="mt-1 text-xs text-muted">
				{#if email && !email.manual}Read from the media server. An address you type here replaces it.{:else}Kept in Waywatch only. The media server is not changed.{/if}
			</p>
		</div>
		{#if whmcs}
			<div>
				<label class="label" for="cd-client">WHMCS client ID</label>
				<input id="cd-client" class="input num" inputmode="numeric" autocomplete="off" bind:value={client} aria-invalid={clientError ? 'true' : undefined} aria-describedby="cd-client-h" />
				<p id="cd-client-h" class="mt-1 text-xs {clientError ? 'text-bad' : 'text-muted'}">{clientError || 'The number after “userid=” in the client’s address in WHMCS. Leave empty for none.'}</p>
				{#if linkedClients.length > 1}
					<label class="mt-2 flex items-center gap-2 text-sm">
						<input type="checkbox" class="checkbox" bind:checked={allLinked} />
						Use for all {linkedClients.length} linked accounts of this person
					</label>
				{/if}
			</div>
		{/if}
	</form>
	{#if error}<Notice kind="bad" class="mt-3" title={error.message} hint={error.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="submit" form="contact-form" class="btn btn-primary" disabled={busy || (whmcs && parsed === undefined)}>{busy ? 'Saving…' : 'Save'}</button>
	{/snippet}
</Dialog>
