<script lang="ts">
	// Connects the own account to the single sign-on provider. Nothing is
	// shown when the operator has not set one up.
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { session } from '../../session.svelte.ts';
	import { ssoError } from '../../sso.ts';
	import Notice from '../Notice.svelte';
	import Section from './Section.svelte';

	const status = new Async<{ name: string; linked: boolean }>();
	onMount(() => void status.get('/api/v1/auth/oidc'));
	const result = page.url.searchParams.get('sso');
	const failed = ssoError(result);

	let busy = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);
	async function connect() {
		busy = true;
		error = null;
		try {
			location.href = (await api.post<{ url: string }>('/api/v1/auth/oidc/link', {})).url;
		} catch (err) {
			error = errorText(err);
			busy = false;
		}
	}
</script>

{#if status.data?.name}
	<Section title="Single sign-on" description="Sign in with {status.data.name} instead of your password.">
		<div class="space-y-3 text-sm">
			{#if failed}<Notice kind="bad" title={failed.title} hint={failed.hint} />{/if}
			{#if result === 'linked'}<Notice kind="ok" title="Connected. You can now sign in with {status.data.name}." />{/if}
			<p class="text-muted">
				{status.data.linked ? 'This account is connected. Connecting again replaces the identity it belongs to.' : 'This account is not connected yet.'}
				Your password keeps working{session.principal?.totp_enabled ? ', and your second factor is asked either way' : ''}.
			</p>
			{#if error}<Notice kind="bad" title={error.message} hint={error.hint} />{/if}
			<button type="button" class="btn" disabled={busy} onclick={connect}>{status.data.linked ? 'Connect again' : `Connect ${status.data.name}`}</button>
		</div>
	</Section>
{/if}
