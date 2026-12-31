<script lang="ts">
	import { api, errorText } from '../../api.ts';
	import { applyMe, logout, session } from '../../session.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import type { MeResponse, TotpConfirm, TotpSetup } from '../../types.ts';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import CopyButton from './CopyButton.svelte';
	import Section from './Section.svelte';
	import SsoSection from './SsoSection.svelte';

	const p = $derived(session.principal);

	// ------------------------------------------------ password
	let current = $state('');
	let next = $state('');
	let confirm = $state('');
	let pwBusy = $state(false);
	let pwError = $state<{ message: string; hint: string } | null>(null);
	let pwTouched = $state(false);
	const pwTooShort = $derived(next.length > 0 && next.length < 10);
	const pwMismatch = $derived(confirm.length > 0 && confirm !== next);

	async function changePassword(e: SubmitEvent) {
		e.preventDefault();
		pwTouched = true;
		pwError = null;
		if (!current || next.length < 10 || next !== confirm) return;
		pwBusy = true;
		try {
			await api.post('/api/v1/auth/password', { current_password: current, new_password: next });
			current = next = confirm = '';
			pwTouched = false;
			toast('Password changed. Other sessions were signed out.');
		} catch (err) {
			pwError = errorText(err);
		} finally {
			pwBusy = false;
		}
	}

	// ------------------------------------------------ two-factor
	let setup = $state<TotpSetup | null>(null);
	let setupBusy = $state(false);
	let code = $state('');
	let codes = $state<TotpConfirm | null>(null);
	let tfError = $state<{ message: string; hint: string } | null>(null);
	let disablePassword = $state('');
	let disableCode = $state('');
	let disableOpen = $state(false);

	const groupedSecret = $derived(setup ? (setup.secret.match(/.{1,4}/g) ?? []).join(' ') : '');

	async function refreshMe() {
		try {
			applyMe(await api.get<MeResponse>('/api/v1/auth/me'));
		} catch {
			/* the global handler deals with 401 */
		}
	}

	async function startSetup() {
		tfError = null;
		setupBusy = true;
		try {
			setup = await api.post<TotpSetup>('/api/v1/auth/totp/setup', {});
			code = '';
		} catch (err) {
			tfError = errorText(err);
		} finally {
			setupBusy = false;
		}
	}

	async function confirmSetup(e: SubmitEvent) {
		e.preventDefault();
		tfError = null;
		if (!/^\d{6}$/.test(code.trim())) {
			tfError = { message: 'Enter the 6-digit code from your authenticator app.', hint: '' };
			return;
		}
		setupBusy = true;
		try {
			codes = await api.post<TotpConfirm>('/api/v1/auth/totp/confirm', { code: code.trim() });
			setup = null;
			code = '';
			await refreshMe();
			toast('Two-factor authentication is on.');
		} catch (err) {
			tfError = errorText(err);
		} finally {
			setupBusy = false;
		}
	}

	async function disable(e: SubmitEvent) {
		e.preventDefault();
		tfError = null;
		if (!disablePassword || !disableCode.trim()) {
			tfError = { message: 'Enter your password and a current code or recovery code.', hint: '' };
			return;
		}
		setupBusy = true;
		try {
			await api.post('/api/v1/auth/totp/disable', {
				password: disablePassword,
				code: disableCode.trim()
			});
			disablePassword = disableCode = '';
			disableOpen = false;
			await refreshMe();
			toast('Two-factor authentication is off.');
		} catch (err) {
			tfError = errorText(err);
		} finally {
			setupBusy = false;
		}
	}

	function downloadCodes() {
		if (!codes) return;
		const body =
			`Waywatch recovery codes for ${p?.username ?? ''}\n` +
			`Generated ${new Date().toISOString()}\n` +
			`Each code works once.\n\n` +
			codes.recovery_codes.join('\n') +
			'\n';
		const url = URL.createObjectURL(new Blob([body], { type: 'text/plain' }));
		const a = document.createElement('a');
		a.href = url;
		a.download = 'waywatch-recovery-codes.txt';
		document.body.appendChild(a);
		a.click();
		a.remove();
		setTimeout(() => URL.revokeObjectURL(url), 1000);
	}
</script>

<div class="space-y-gutter">
	<Section title="Profile">
		{#snippet actions()}
			<button type="button" class="btn btn-sm" onclick={logout}>
				<Icon name="logout" size={14} /> Sign out
			</button>
		{/snippet}
		<dl class="kv">
			<dt>Username</dt>
			<dd class="font-medium">{p?.username}</dd>
			<dt>Role</dt>
			<dd class="capitalize">{p?.role}</dd>
			<dt>Server access</dt>
			<dd>{p?.server_scope ? `${p.server_scope.length} selected server(s)` : 'All servers'}</dd>
			{#if p?.via_token}
				<dt>Signed in with</dt>
				<dd>API token</dd>
			{/if}
		</dl>
	</Section>

	<SsoSection />

	<Section title="Change password" description="Changing your password signs out your other sessions.">
		<form class="grid max-w-md gap-3" onsubmit={changePassword} novalidate>
			<div>
				<label class="label" for="pw-current">Current password</label>
				<input
					id="pw-current"
					class="input"
					type="password"
					autocomplete="current-password"
					bind:value={current}
					aria-invalid={pwTouched && !current ? 'true' : undefined}
				/>
			</div>
			<div>
				<label class="label" for="pw-new">New password</label>
				<input
					id="pw-new"
					class="input"
					type="password"
					autocomplete="new-password"
					minlength="10"
					maxlength="256"
					bind:value={next}
					aria-invalid={pwTooShort || (pwTouched && next.length < 10) ? 'true' : undefined}
					aria-describedby="pw-new-help"
				/>
				<p id="pw-new-help" class="help {pwTooShort ? 'text-bad!' : ''}">At least 10 characters.</p>
			</div>
			<div>
				<label class="label" for="pw-confirm">Confirm new password</label>
				<input
					id="pw-confirm"
					class="input"
					type="password"
					autocomplete="new-password"
					bind:value={confirm}
					aria-invalid={pwMismatch ? 'true' : undefined}
					aria-describedby="pw-confirm-help"
				/>
				{#if pwMismatch}<p id="pw-confirm-help" class="help text-bad!">The passwords do not match.</p>{/if}
			</div>
			{#if pwError}<Notice kind="bad" title={pwError.message} hint={pwError.hint} />{/if}
			<div>
				<button type="submit" class="btn btn-primary" disabled={pwBusy || p?.via_token}>
					{pwBusy ? 'Saving…' : 'Change password'}
				</button>
			</div>
		</form>
	</Section>

	<Section
		title="Two-factor authentication"
		description="Require a code from an authenticator app in addition to your password."
	>
		<div class="space-y-4">
			<p class="flex items-center gap-2 text-sm">
				Status:
				{#if p?.totp_enabled}
					<span class="badge text-ok"><Icon name="shield" size={12} /> On</span>
				{:else}
					<span class="badge text-subtle">Off</span>
				{/if}
			</p>

			{#if tfError}<Notice kind="bad" title={tfError.message} hint={tfError.hint} />{/if}

			{#if codes}
				<div class="space-y-3 rounded-md border border-warn/40 bg-warn-soft p-3">
					<p class="text-sm font-medium text-fg">Save your recovery codes now</p>
					<p class="text-sm text-muted">
						{codes.note ?? 'Each code signs you in once if you lose your authenticator. They will not be shown again.'}
					</p>
					<ul class="grid grid-cols-2 gap-x-6 gap-y-1 font-mono text-sm sm:grid-cols-3" aria-label="Recovery codes">
						{#each codes.recovery_codes as c (c)}<li class="num">{c}</li>{/each}
					</ul>
					<div class="flex flex-wrap gap-2">
						<CopyButton text={codes.recovery_codes.join('\n')} label="Copy codes" />
						<button type="button" class="btn btn-sm" onclick={downloadCodes}>
							<Icon name="download" size={14} /> Download .txt
						</button>
						<button type="button" class="btn btn-sm btn-ghost" onclick={() => (codes = null)}>
							I have saved them
						</button>
					</div>
				</div>
			{/if}

			{#if !p?.totp_enabled}
				{#if !setup}
					<button type="button" class="btn btn-primary" onclick={startSetup} disabled={setupBusy || p?.via_token}>
						<Icon name="shield" size={14} />
						{setupBusy ? 'Preparing…' : 'Enable two-factor'}
					</button>
				{:else}
					<div class="space-y-3">
						<ol class="list-decimal space-y-3 pl-5 text-sm text-muted">
							<li>
								Add this secret to your authenticator app (or open the link on a device that has one).
								<div class="mt-2 flex flex-wrap items-center gap-2">
									<code class="rounded bg-sunken px-2 py-1 font-mono text-sm tracking-wider text-fg">{groupedSecret}</code>
									<CopyButton text={setup.secret} label="Copy secret" />
								</div>
								<a class="link mt-1 inline-block break-all text-xs" href={setup.otpauth_url}>{setup.otpauth_url}</a>
							</li>
							<li>
								Enter the 6-digit code the app shows.
								<form class="mt-2 flex max-w-sm flex-wrap items-end gap-2" onsubmit={confirmSetup}>
									<div class="flex-1">
										<label class="label" for="tf-code">Verification code</label>
										<input
											id="tf-code"
											class="input num font-mono tracking-widest"
											inputmode="numeric"
											autocomplete="one-time-code"
											maxlength="6"
											bind:value={code}
										/>
									</div>
									<button type="submit" class="btn btn-primary" disabled={setupBusy}>
										{setupBusy ? 'Verifying…' : 'Turn on'}
									</button>
									<button type="button" class="btn btn-ghost" onclick={() => (setup = null)}>Cancel</button>
								</form>
							</li>
						</ol>
					</div>
				{/if}
			{:else if !disableOpen}
				<button type="button" class="btn" onclick={() => (disableOpen = true)} disabled={p?.via_token}>
					Disable two-factor
				</button>
			{:else}
				<form class="grid max-w-md gap-3" onsubmit={disable} novalidate>
					<div>
						<label class="label" for="tf-dis-pw">Password</label>
						<input id="tf-dis-pw" class="input" type="password" autocomplete="current-password" bind:value={disablePassword} />
					</div>
					<div>
						<label class="label" for="tf-dis-code">Code or recovery code</label>
						<input
							id="tf-dis-code"
							class="input font-mono"
							autocomplete="one-time-code"
							placeholder="123456 or xxxx-xxxx-xxxx"
							bind:value={disableCode}
						/>
					</div>
					<div class="flex gap-2">
						<button type="submit" class="btn btn-danger" disabled={setupBusy}>
							{setupBusy ? 'Disabling…' : 'Disable two-factor'}
						</button>
						<button type="button" class="btn btn-ghost" onclick={() => (disableOpen = false)}>Cancel</button>
					</div>
				</form>
			{/if}
		</div>
	</Section>
</div>
