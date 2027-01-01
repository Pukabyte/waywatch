<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { api, ApiError, errorText } from '#lib/api.ts';
	import { applyMe, can, session } from '#lib/session.svelte.ts';
	import { providerLabel } from '#lib/format.ts';
	import type { MeResponse, Server, SetupStatus } from '#lib/types.ts';
	import Logo from '#lib/components/Logo.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import ServerForm from '#lib/components/ServerForm.svelte';
	import ProviderBadge from '#lib/components/ProviderBadge.svelte';
	import SetupPrivacyStep from '#lib/components/privacy/SetupPrivacyStep.svelte';

	type Step = 'loading' | 'admin' | 'server' | 'privacy' | 'done';
	let step = $state<Step>('loading');
	let added = $state<Server[]>([]);
	let formKey = $state(0);
	let showForm = $state(true);

	let username = $state('admin');
	let password = $state('');
	let confirm = $state('');
	let busy = $state(false);
	let error = $state<{ message: string; hint: string; done?: boolean } | null>(null);
	let touched = $state(false);

	const usernameError = $derived.by(() => {
		const u = username.trim();
		if (u.length < 2 || u.length > 64) return 'Use 2 to 64 characters.';
		if (!/^[A-Za-z0-9._\-@]+$/.test(u)) return 'Use letters, digits and . _ - @ only.';
		return '';
	});
	const passwordError = $derived(
		password.length < 10 ? 'At least 10 characters.' : password.length > 256 ? 'At most 256 characters.' : ''
	);
	const confirmError = $derived(confirm !== password ? 'The passwords do not match.' : '');

	onMount(async () => {
		try {
			const st = await api.get<SetupStatus>('/api/v1/setup/status', { skipAuthRedirect: true });
			if (st.setup_required) step = 'admin';
			else if (session.principal) step = 'server';
			else await goto(resolve('/login'), { replace: true });
		} catch (err) {
			error = errorText(err);
			step = 'admin';
		}
	});

	async function createAdmin(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		error = null;
		if (usernameError || passwordError || confirmError) return;
		busy = true;
		try {
			const me = await api.post<MeResponse>(
				'/api/v1/setup/admin',
				{ username: username.trim(), password },
				{ skipAuthRedirect: true }
			);
			applyMe(me);
			password = '';
			confirm = '';
			step = 'server';
		} catch (err) {
			const t = errorText(err);
			error = { ...t, done: err instanceof ApiError && err.code === 'setup_done' };
		} finally {
			busy = false;
		}
	}

	function onSaved(s: Server) {
		added.push(s);
		showForm = false;
	}

	function addAnother() {
		formKey++;
		showForm = true;
	}

	const steps: { id: Step; label: string }[] = [
		{ id: 'admin', label: 'Administrator' },
		{ id: 'server', label: 'Media servers' },
		{ id: 'privacy', label: 'Privacy' },
		{ id: 'done', label: 'Finish' }
	];
	const stepIndex = $derived(steps.findIndex((s) => s.id === step));
</script>

<svelte:head><title>Set up · Waywatch</title></svelte:head>

<main class="mx-auto flex min-h-dvh w-full max-w-2xl flex-col px-4 py-8 sm:py-12">
	<div class="mb-8 flex items-center justify-between gap-4">
		<Logo width={180} wordmark />
		<span class="text-xs text-subtle">First-run setup</span>
	</div>

	<ol class="mb-6 flex items-center gap-2 text-xs" aria-label="Setup progress">
		{#each steps as s, i (s.id)}
			<li class="flex flex-1 items-center gap-2" aria-current={s.id === step ? 'step' : undefined}>
				<span
					class="grid size-6 shrink-0 place-items-center rounded-full border text-[0.7rem] font-semibold {i < stepIndex
						? 'border-accent bg-accent text-accent-fg'
						: i === stepIndex
							? 'border-accent text-accent'
							: 'border-line-strong text-subtle'}"
				>
					{#if i < stepIndex}<Icon name="check" size={12} strokeWidth={2.5} /><span class="sr-only">Done:</span>{:else}{i + 1}{/if}
				</span>
				<span class={i === stepIndex ? 'font-medium text-fg' : 'text-muted'}>{s.label}</span>
				{#if i < steps.length - 1}<span class="h-px flex-1 bg-line" aria-hidden="true"></span>{/if}
			</li>
		{/each}
	</ol>

	{#if step === 'loading'}
		<p class="text-sm text-muted" role="status">Checking setup status…</p>
	{:else if step === 'admin'}
		<section class="card p-5 sm:p-6" aria-labelledby="admin-h">
			<h1 id="admin-h" class="text-lg font-semibold">Create the administrator account</h1>
			<p class="mt-1 text-sm text-muted">
				This account manages Waywatch itself. It is separate from your media server accounts.
			</p>
			{#if error}
				<Notice kind="bad" class="mt-4" title={error.message} hint={error.hint}>
					{#if error.done}<a class="link" href={resolve('/login')}>Go to sign in</a>{/if}
				</Notice>
			{/if}
			<form class="mt-5 space-y-4" onsubmit={createAdmin} novalidate>
				<div>
					<label class="label" for="su-user">Username</label>
					<input id="su-user" class="input" autocomplete="username" autocapitalize="none" spellcheck="false" bind:value={username}
						aria-invalid={touched && usernameError ? 'true' : undefined} aria-describedby="su-user-h" />
					<p id="su-user-h" class="help {touched && usernameError ? 'text-bad!' : ''}">{touched && usernameError ? usernameError : 'Letters, digits and . _ - @'}</p>
				</div>
				<div class="grid gap-4 sm:grid-cols-2">
					<div>
						<label class="label" for="su-pw">Password</label>
						<input id="su-pw" class="input" type="password" autocomplete="new-password" bind:value={password}
							aria-invalid={touched && passwordError ? 'true' : undefined} aria-describedby="su-pw-h" />
						<p id="su-pw-h" class="help {touched && passwordError ? 'text-bad!' : ''}">
							{touched && passwordError ? passwordError : 'At least 10 characters. A passphrase works well.'}
						</p>
					</div>
					<div>
						<label class="label" for="su-pw2">Confirm password</label>
						<input id="su-pw2" class="input" type="password" autocomplete="new-password" bind:value={confirm}
							aria-invalid={touched && confirmError ? 'true' : undefined} aria-describedby="su-pw2-h" />
						<p id="su-pw2-h" class="help {touched && confirmError ? 'text-bad!' : ''}">{touched && confirmError ? confirmError : ' '}</p>
					</div>
				</div>
				<div class="flex justify-end border-t border-line pt-4">
					<button type="submit" class="btn btn-primary" disabled={busy}>
						{busy ? 'Creating…' : 'Create account and continue'}
						<Icon name="arrow-right" size={14} />
					</button>
				</div>
			</form>
		</section>
	{:else if step === 'server'}
		<section class="card p-5 sm:p-6" aria-labelledby="srv-h">
			<h1 id="srv-h" class="text-lg font-semibold">
				{added.length ? 'Media servers' : 'Add your first media server'}
			</h1>
			<p class="mt-1 text-sm text-muted">
				Waywatch monitors Emby, Jellyfin, Plex and Silo. It tests the connection and detects which features the server
				supports before saving.
			</p>

			{#if added.length}
				<ul class="mt-4 space-y-2" aria-label="Added servers">
					{#each added as s (s.id)}
						<li class="flex items-center gap-3 rounded-md border border-line bg-raised px-3 py-2 text-sm">
							<Icon name="check-circle" class="text-ok" label="Added" />
							<span class="font-medium text-fg">{s.name}</span>
							<ProviderBadge provider={s.provider} />
							<span class="ml-auto truncate font-mono text-xs text-subtle">{s.url}</span>
						</li>
					{/each}
				</ul>
			{/if}

			{#if showForm}
				<div class="mt-5">
					{#key formKey}
						<ServerForm onsaved={onSaved} submitLabel="Save server" />
					{/key}
				</div>
				<div class="mt-4 flex justify-start">
					<button type="button" class="btn btn-ghost btn-sm" onclick={() => (step = can('settings.manage') ? 'privacy' : 'done')}>
						{added.length ? 'Cancel and finish' : 'Skip for now'}
					</button>
				</div>
			{:else}
				<Notice kind="ok" class="mt-4" title="{added[added.length - 1]?.name} was added">
					Waywatch has started monitoring it. {providerLabel(added[added.length - 1]?.provider)} sessions appear in Live Activity within seconds.
				</Notice>
				<div class="mt-5 flex flex-wrap justify-end gap-2 border-t border-line pt-4">
					<button type="button" class="btn" onclick={addAnother}><Icon name="plus" size={14} /> Add another server</button>
					<button type="button" class="btn btn-primary" onclick={() => (step = can('settings.manage') ? 'privacy' : 'done')}>Continue <Icon name="arrow-right" size={14} /></button>
				</div>
			{/if}
		</section>
	{:else if step === 'privacy'}
		<SetupPrivacyStep ondone={() => (step = 'done')} />
	{:else}
		<section class="card p-5 text-center sm:p-8" aria-labelledby="done-h">
			<div class="mx-auto mb-3 grid size-11 place-items-center rounded-full bg-accent-soft text-accent">
				<Icon name="check" size={20} strokeWidth={2.25} />
			</div>
			<h1 id="done-h" class="text-lg font-semibold">Waywatch is ready</h1>
			<p class="mx-auto mt-1 max-w-md text-sm text-muted">
				{#if added.length}
					Monitoring {added.length} {added.length === 1 ? 'server' : 'servers'}. History builds up from now on as people watch.
					Plays from before today can be imported from the Playback Reporting plugin, a Jellystat backup or a file.
				{:else}
					No servers yet. Add one any time from Servers.
				{/if}
			</p>
			<div class="mt-6 flex justify-center gap-2">
				{#if !added.length}
					<a class="btn" href={resolve('servers')}>Add a server</a>
				{/if}
				{#if added.length && can('history.import')}
					<a class="btn" href={resolve('history/import')}>Import past history</a>
				{/if}
				<a class="btn btn-primary" href={resolve('')}>Open the overview</a>
			</div>
		</section>
	{/if}
</main>
