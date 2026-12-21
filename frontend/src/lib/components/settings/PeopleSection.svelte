<script lang="ts">
	// Automatic linking of accounts that share a name across servers.
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, errorText } from '../../api.ts';
	import { session } from '../../session.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import ErrorState from '../ErrorState.svelte';
	import Notice from '../Notice.svelte';
	import Switch from '../notifications/Switch.svelte';
	import Section from './Section.svelte';

	let enabled = $state<boolean | null>(null);
	let loadError = $state<unknown>(null);
	let busy = $state(false);
	const scoped = $derived(session.principal?.server_scope != null);

	async function load() {
		loadError = null;
		try {
			enabled = (await api.get<{ auto_link: boolean }>('/api/v1/people/settings')).auto_link;
		} catch (err) {
			loadError = err;
		}
	}
	onMount(() => void load());

	async function change(next: boolean) {
		busy = true;
		try {
			const r = await api.put<{ auto_link: boolean; linked: number }>('/api/v1/people/settings', { auto_link: next });
			enabled = r.auto_link;
			toast(r.auto_link ? (r.linked ? `Linked ${r.linked} accounts.` : 'Automatic linking is on.') : 'Automatic linking is off.');
		} catch (err) {
			toast(errorText(err).message, 'bad');
		} finally {
			busy = false;
		}
	}
</script>

<Section
	title="Linked people"
	description="Accounts with the same name on different servers become one person, so each viewer has one page."
>
	{#if loadError}
		<ErrorState error={loadError} what="the people settings" onretry={load} />
	{:else if enabled === null}
		<div class="skeleton h-10"></div>
	{:else}
		<div class="flex flex-wrap items-start justify-between gap-3">
			<div class="min-w-0 max-w-prose">
				<p class="text-sm font-medium text-fg">Link accounts with the same name automatically</p>
				<p class="mt-0.5 text-xs text-muted">
					Names are compared ignoring case and surrounding spaces, and only across different servers. Two accounts on one
					server are never merged, links an administrator made are never changed, and an account that was unlinked is never
					linked again. Turning this off keeps existing links.
				</p>
			</div>
			<Switch checked={enabled} label="Link accounts with the same name automatically" {busy} disabled={scoped} onchange={change} />
		</div>
		{#if scoped}
			<Notice kind="info" class="mt-3">Accounts restricted to specific servers cannot change this setting.</Notice>
		{/if}
		<p class="mt-4 text-xs text-muted">
			A matching name is not proof of the same person. Review and undo links on the
			<a class="text-accent hover:underline" href={resolve('users/people')}>People page</a>; every automatic link is in the audit log.
		</p>
	{/if}
</Section>
