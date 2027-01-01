<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, ApiError } from '#lib/api.ts';
	import { applyMe, hasCsrf, resumeMfa, safeNext, session } from '#lib/session.svelte.ts';
	import { ssoError } from '#lib/sso.ts';
	import type { MeResponse } from '#lib/types.ts';
	import Logo from '#lib/components/Logo.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Icon from '#lib/components/Icon.svelte';

	const next = $derived(safeNext(page.url.searchParams.get('next')));
	const wantMfa = page.url.searchParams.get('step') === 'mfa';

	let step = $state<'password' | 'mfa'>(wantMfa && hasCsrf() ? 'mfa' : 'password');
	let mfaExpired = $state(false);
	onMount(async () => {
		if (!wantMfa || hasCsrf()) return;
		if (await resumeMfa().catch(() => false)) step = 'mfa';
		else mfaExpired = true;
	});

	let username = $state('');
	let password = $state('');
	let code = $state('');
	let busy = $state(false);
	const sso = ssoError(page.url.searchParams.get('sso'));
	let error = $state<{ kind: 'bad' | 'warn'; title: string; hint?: string } | null>(sso && { kind: 'bad', ...sso });
	let retryUntil = $state(0);
	let now = $state(Date.now());
	const timer = setInterval(() => (now = Date.now()), 1000);
	onDestroy(() => clearInterval(timer));
	const waitSeconds = $derived(Math.max(0, Math.ceil((retryUntil - now) / 1000)));

	function explain(err: unknown) {
		if (err instanceof ApiError) {
			if (err.status === 429) {
				const s = err.retryAfter ?? 60;
				retryUntil = Date.now() + s * 1000;
				return { kind: 'warn' as const, title: 'Too many attempts.', hint: 'Wait for the timer to finish, then try again.' };
			}
			if (err.status === 423) {
				return {
					kind: 'warn' as const,
					title: err.message || 'This account is temporarily locked.',
					hint: 'Repeated failed attempts lock the account for a few minutes. Try again later.'
				};
			}
			if (err.code === 'invalid_code') {
				return { kind: 'bad' as const, title: err.message || 'That code is not valid.', hint: 'Codes change every 30 seconds. Check your device clock, or use a recovery code.' };
			}
			return { kind: 'bad' as const, title: err.message, hint: err.hint };
		}
		return { kind: 'bad' as const, title: err instanceof Error ? err.message : String(err) };
	}

	async function finish(me: MeResponse) {
		applyMe(me);
		if (me.account.mfa_pending) {
			step = 'mfa';
			code = '';
			return;
		}
		await goto(next, { replace: true });
	}

	async function submitPassword(e: SubmitEvent) {
		e.preventDefault();
		error = null;
		if (!username.trim() || !password) {
			error = { kind: 'bad', title: 'Enter your username and password.' };
			return;
		}
		busy = true;
		try {
			const me = await api.post<MeResponse>(
				'/api/v1/auth/login',
				{ username: username.trim(), password },
				{ skipAuthRedirect: true }
			);
			password = '';
			await finish(me);
		} catch (err) {
			error = explain(err);
		} finally {
			busy = false;
		}
	}

	async function submitCode(e: SubmitEvent) {
		e.preventDefault();
		error = null;
		const c = code.trim();
		if (!c) {
			error = { kind: 'bad', title: 'Enter the code from your authenticator app or a recovery code.' };
			return;
		}
		busy = true;
		try {
			const me = await api.post<MeResponse>('/api/v1/auth/totp/verify', { code: c }, { skipAuthRedirect: true });
			await finish(me);
		} catch (err) {
			if (err instanceof ApiError && err.status === 401 && err.code !== 'invalid_code') {
				step = 'password';
				error = { kind: 'warn', title: 'Your sign-in expired.', hint: 'Enter your password again.' };
			} else {
				error = explain(err);
			}
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head><title>Sign in · Waywatch</title></svelte:head>

<main class="grid min-h-dvh place-items-center px-4 py-10">
	<div class="w-full max-w-md">
		<div class="mb-8 flex flex-col items-center text-center">
			<Logo width={220} wordmark />
			<h1 class="mt-5 text-2xl font-semibold tracking-tight">{step === 'mfa' ? 'Two-factor verification' : 'Sign in to Waywatch'}</h1>
			<p class="mt-1 text-sm text-muted">Every stream. Every server. One view.</p>
		</div>

		<div class="card p-6 sm:p-8">
			{#if mfaExpired && step === 'password' && !error}
				<Notice kind="info" class="mb-4" title="Verification required">Enter your password again to continue with two-factor verification.</Notice>
			{/if}
			{#if error}
				<Notice kind={error.kind} class="mb-4" title={error.title} hint={error.hint}>
					{#if waitSeconds > 0}<span class="num">Try again in {waitSeconds} s.</span>{/if}
				</Notice>
			{/if}

			{#if step === 'password'}
				<form class="space-y-4" onsubmit={submitPassword} novalidate>
					<div>
						<label class="label" for="username">Username</label>
						<!-- svelte-ignore a11y_autofocus -->
						<input id="username" class="input" autocomplete="username" autocapitalize="none" spellcheck="false" bind:value={username} autofocus />
					</div>
					<div>
						<label class="label" for="password">Password</label>
						<input id="password" class="input" type="password" autocomplete="current-password" bind:value={password} />
					</div>
					<button type="submit" class="btn btn-primary w-full" disabled={busy || waitSeconds > 0}>
						{busy ? 'Signing in…' : 'Sign in'}
					</button>
				</form>
				{#if session.ssoName}
					<a class="btn mt-3 w-full" href="/api/v1/auth/oidc/start?next={encodeURIComponent(next)}" data-sveltekit-reload>Sign in with {session.ssoName}</a>
				{/if}
			{:else}
				<form class="space-y-4" onsubmit={submitCode} novalidate>
					<p class="text-sm text-muted">Enter the 6-digit code from your authenticator app, or one of your recovery codes.</p>
					<div>
						<label class="label" for="code">Verification code</label>
						<!-- svelte-ignore a11y_autofocus -->
						<input
							id="code"
							class="input text-center font-mono text-lg tracking-widest"
							autocomplete="one-time-code"
							autocapitalize="none"
							spellcheck="false"
							maxlength="32"
							placeholder="123456"
							bind:value={code}
							autofocus
							aria-describedby="code-help"
						/>
						<p id="code-help" class="help">Recovery codes look like xxxx-xxxx-xxxx and work once.</p>
					</div>
					<button type="submit" class="btn btn-primary w-full" disabled={busy || waitSeconds > 0}>
						{busy ? 'Verifying…' : 'Verify'}
					</button>
					<button type="button" class="btn btn-ghost w-full" onclick={() => { step = 'password'; error = null; }}>
						<Icon name="chevron-left" size={14} /> Use a different account
					</button>
				</form>
			{/if}
		</div>
		<p class="mt-6 text-center text-xs text-subtle">Waywatch{session.version ? ` · ${session.version}` : ''}</p>
	</div>
</main>
