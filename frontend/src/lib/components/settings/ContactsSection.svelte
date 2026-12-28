<script lang="ts">
	// Email addresses of media server accounts, and links to WHMCS clients.
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { session } from '../../session.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import { plural } from '../../format.ts';
	import ErrorState from '../ErrorState.svelte';
	import Notice from '../Notice.svelte';
	import Switch from '../notifications/Switch.svelte';
	import Section from './Section.svelte';

	interface PeopleSettings {
		server_emails: boolean;
		emails: number;
		email_failures: { server_name: string; message: string }[];
	}

	let emails = $state<boolean | null>(null);
	let adminUrl = $state('');
	let savedUrl = $state('');
	let loadError = $state<unknown>(null);
	let busy = $state(false);
	let savingUrl = $state(false);
	let urlError = $state('');
	let failures = $state<PeopleSettings['email_failures']>([]);
	const scoped = $derived(session.principal?.server_scope != null);

	async function load() {
		loadError = null;
		try {
			const [p, w] = await Promise.all([
				api.get<{ server_emails: boolean }>('/api/v1/people/settings'),
				api.get<{ admin_url: string }>('/api/v1/whmcs/settings')
			]);
			emails = p.server_emails;
			adminUrl = savedUrl = w.admin_url;
		} catch (err) {
			loadError = err;
		}
	}
	onMount(() => void load());

	async function changeEmails(next: boolean) {
		busy = true;
		failures = [];
		try {
			const r = await api.put<PeopleSettings>('/api/v1/people/settings', { server_emails: next });
			emails = r.server_emails;
			failures = r.email_failures;
			toast(r.server_emails ? `Found ${plural(r.emails, 'email address', 'email addresses')}.` : 'Email addresses read from servers were deleted.');
		} catch (err) {
			toast(errorText(err).message, 'bad');
		} finally {
			busy = false;
		}
	}

	async function saveUrl(e: SubmitEvent) {
		e.preventDefault();
		savingUrl = true;
		urlError = '';
		try {
			const r = await api.put<{ admin_url: string }>('/api/v1/whmcs/settings', { admin_url: adminUrl });
			adminUrl = savedUrl = r.admin_url;
			toast(r.admin_url ? 'WHMCS links are on.' : 'WHMCS links are off.');
		} catch (err) {
			urlError = errorText(err).message;
		} finally {
			savingUrl = false;
		}
	}
</script>

<Section title="Contact details" description="Email addresses and billing clients on user profiles. Only accounts that manage users see email addresses.">
	{#if loadError}
		<ErrorState error={loadError} what="the contact settings" onretry={load} />
	{:else if emails === null}
		<div class="skeleton h-24"></div>
	{:else}
		<div class="flex flex-wrap items-start justify-between gap-3">
			<div class="min-w-0 max-w-prose">
				<p class="text-sm font-medium text-fg">Read email addresses from the media servers</p>
				<p class="mt-0.5 text-xs text-muted">
					Silo reports them. For Plex they come from plex.tv, which is asked with the server’s token. Emby has them only for
					accounts linked to Emby Connect with an address. Jellyfin has none, so type those on each user’s page. Turning this
					off deletes the addresses that were read and keeps typed ones.
				</p>
			</div>
			<Switch checked={emails} label="Read email addresses from the media servers" {busy} disabled={scoped} onchange={changeEmails} />
		</div>
		{#each failures as f (f.server_name)}
			<Notice kind="warn" class="mt-3" title="Addresses could not be read from {f.server_name}" hint={f.message} />
		{/each}

		<form class="mt-5 border-t border-line pt-4" onsubmit={saveUrl} novalidate>
			<label class="label" for="whmcs-url">WHMCS admin address</label>
			<div class="flex flex-wrap gap-2">
				<input
					id="whmcs-url"
					class="input min-w-0 flex-1 basis-72"
					type="url"
					autocomplete="off"
					placeholder="https://billing.example.com/admin"
					maxlength="500"
					bind:value={adminUrl}
					disabled={scoped}
					aria-invalid={urlError ? 'true' : undefined}
					aria-describedby="whmcs-url-h"
				/>
				<button type="submit" class="btn" disabled={scoped || savingUrl || adminUrl.trim() === savedUrl}>{savingUrl ? 'Saving…' : 'Save'}</button>
			</div>
			<p id="whmcs-url-h" class="mt-1 max-w-prose text-xs {urlError ? 'text-bad' : 'text-muted'}" aria-live="polite">
				{urlError ||
					'With an address set, each user’s page can hold a client ID and open that client in WHMCS. Waywatch only builds the link and never contacts WHMCS. If your client pages have another address, enter it with {id} in place of the client ID.'}
			</p>
		</form>
		{#if scoped}
			<Notice kind="info" class="mt-3">Accounts restricted to specific servers cannot change these settings.</Notice>
		{/if}
	{/if}
</Section>
