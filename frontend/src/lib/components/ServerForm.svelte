<script lang="ts">
	// Add or edit a media server: platform, address, API key, TLS options,
	// a step-by-step connection test and the detected capability matrix.
	// Used by the setup wizard and the Servers page.
	import { api, ApiError, errorText } from '../api.ts';
	import ServiceLogo from './ServiceLogo.svelte';
	import { providerLabel } from '../format.ts';
	import type { LocalDbTestResult, ProviderKind, Server, TestResult } from '../types.ts';
	import CapabilityMatrix from './CapabilityMatrix.svelte';
	import Icon from './Icon.svelte';
	import Notice from './Notice.svelte';
	import TestSteps from './TestSteps.svelte';

	interface Props {
		/** Existing server to edit; omit to add a new one. */
		server?: Server | null;
		onsaved: (server: Server) => void;
		oncancel?: () => void;
		submitLabel?: string;
	}
	let { server = null, onsaved, oncancel, submitLabel }: Props = $props();

	const editing = $derived(server !== null);
	const uid = Math.random().toString(36).slice(2, 8);

	// svelte-ignore state_referenced_locally
	let provider = $state<'' | ProviderKind>(server?.provider ?? '');
	// svelte-ignore state_referenced_locally
	let name = $state(server?.name ?? '');
	// svelte-ignore state_referenced_locally
	let url = $state(server?.url ?? '');
	let apiKey = $state('');
	let showKey = $state(false);
	let adminApiKey = $state('');
	let adminKeyMode = $state<'keep' | 'replace' | 'remove'>('keep');
	// svelte-ignore state_referenced_locally
	let tlsSkip = $state(server?.tls_skip_verify ?? false);
	let caPem = $state('');
	let caMode = $state<'keep' | 'replace' | 'remove'>('keep');
	// svelte-ignore state_referenced_locally
	let advanced = $state(Boolean(server?.tls_skip_verify || server?.has_ca_cert));

	// svelte-ignore state_referenced_locally
	let localDb = $state(server?.local_db_path ?? '');
	// A saved PostgreSQL URL is never sent back to the browser; leaving the field
	// empty keeps it, and "Remove" clears it.
	// svelte-ignore state_referenced_locally
	let localDbSecretSaved = $state(Boolean(server?.local_db_secret));
	const localDbIsUrl = $derived(/^postgres(ql)?:\/\//i.test(localDb.trim()));
	let localDbResult = $state<LocalDbTestResult | null>(null);
	let localDbTesting = $state(false);

	async function testLocalDb() {
		if (!server) return;
		localDbTesting = true;
		localDbResult = null;
		try {
			localDbResult = await api.post<LocalDbTestResult>(`/api/v1/servers/${server.id}/local-db/test`, localDb.trim() ? { path: localDb.trim() } : {});
		} catch (err) {
			localDbResult = { ok: false, message: errorText(err).message };
		} finally {
			localDbTesting = false;
		}
	}

	// Empty = no limit.
	// svelte-ignore state_referenced_locally
	let max = $state<{ streams?: number | null; transcodes?: number | null }>({ streams: server?.max_streams || null, transcodes: server?.max_video_transcodes || null });

	let test = $state<TestResult | null>(null);
	let testing = $state(false);
	let saving = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);
	let fieldErrors = $state<Record<string, string>>({});

	let detectedProvider = $state<ProviderKind | ''>('');
	const effectiveProvider = $derived<ProviderKind | ''>(provider || detectedProvider);
	$effect(() => { void [provider, url]; detectedProvider = ''; });

	const KEY_HELP: Record<ProviderKind, string[]> = {
		jellyfin: [
			'Open the Jellyfin web interface as an administrator.',
			'Go to Dashboard → API Keys and select +.',
			'Name it "Waywatch", save, and paste the key here.'
		],
		emby: [
			'Open Emby Server settings (the gear icon) as an administrator.',
			'Go to Advanced → API Keys → New API Key.',
			'Name the app "Waywatch", save, and paste the key here.'
		],
		plex: [
			'Sign in to Plex Web as the server owner, open any library item and choose Get Info → View XML.',
			'The address of the page that opens ends in X-Plex-Token=…; copy the value after the equals sign.',
			'Paste it here. Tokens shown this way can be temporary; if Waywatch later reports the token rejected, paste a new one.'
		],
		silo: [
			'Open Silo admin settings and create an API key.',
			'Grant the admin:monitor:read scope (required).',
			'Add admin:sessions:control to allow stopping streams and sending messages.'
		]
	};

	// Changing connection details invalidates an earlier test.
	$effect(() => {
		void [provider, url, apiKey, adminApiKey, adminKeyMode, tlsSkip, caPem, caMode];
		test = null;
	});

	function adminKeyForRequest(): string | undefined {
		if (effectiveProvider !== 'silo') return undefined;
		if (editing && adminKeyMode === 'keep') return undefined;
		if (editing && adminKeyMode === 'remove') return '';
		return adminApiKey.trim();
	}

	function caForRequest(): string | null | undefined {
		if (!advanced) return editing ? undefined : '';
		if (editing && server?.has_ca_cert) {
			if (caMode === 'keep') return undefined;
			if (caMode === 'remove') return '';
		}
		return caPem.trim();
	}

	function validate(forSave: boolean): boolean {
		const fe: Record<string, string> = {};
		if (!url.trim()) fe.url = 'Enter the server address.';
		else if (!/^https?:\/\//i.test(url.trim())) fe.url = 'Start with http:// or https://';
		if (!editing && !apiKey.trim()) fe.apiKey = 'Enter an API key.';
		if (effectiveProvider === 'silo' && editing && adminKeyMode === 'replace' && !adminApiKey.trim()) fe.adminApiKey = 'Enter an administrator API key.';
		if (forSave && editing && !name.trim()) fe.name = 'Enter a name.';
		if (forSave && [max.streams ?? 0, max.transcodes ?? 0].some((n) => !(Number.isInteger(n) && n >= 0 && n <= 10_000))) fe.limits = 'Enter whole numbers from 0 to 10,000, or leave the fields empty.';
		fieldErrors = fe;
		return Object.keys(fe).length === 0;
	}

	async function runTest(): Promise<TestResult | null> {
		error = null;
		if (!validate(false)) return null;
		testing = true;
		try {
			const ca = caForRequest();
			const body: Record<string, unknown> = {
				provider: provider || '',
				url: url.trim(),
				api_key: apiKey.trim(),
				tls_skip_verify: advanced && tlsSkip,
				ca_cert_pem: ca ?? ''
			};
			const administrator = adminKeyForRequest();
			if (administrator !== undefined) body.admin_api_key = administrator;
			if (editing && server) body.server_id = server.id;
			const res = await api.post<TestResult>('/api/v1/servers/test', body);
			detectedProvider = res.provider ?? '';
			test = res;
			if (res.ok && !name.trim() && res.info?.name) name = res.info.name;
			return res;
		} catch (err) {
			error = errorText(err);
			return null;
		} finally {
			testing = false;
		}
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		error = null;
		if (!validate(true)) return;
		let result = test;
		if (!editing && (!result || !result.ok)) {
			result = await runTest();
			if (!result?.ok) return;
		}
		const prov = effectiveProvider;
		if (!prov) {
			error = { message: 'Choose the platform or run the connection test to detect it.', hint: '' };
			return;
		}
		saving = true;
		try {
			const ca = caForRequest();
			const body: Record<string, unknown> = {
				name: name.trim() || result?.info?.name || providerLabel(prov),
				provider: prov,
				url: url.trim(),
				api_key: apiKey.trim(),
				tls_skip_verify: advanced && tlsSkip,
				max_streams: max.streams ?? 0,
				max_video_transcodes: max.transcodes ?? 0
			};
			const administrator = adminKeyForRequest();
			if (administrator !== undefined) body.admin_api_key = administrator;
			if (!(localDbSecretSaved && !localDb.trim())) body.local_db_path = localDb.trim();
			if (ca !== undefined) body.ca_cert_pem = ca;
			let saved: Server;
			if (editing && server) {
				body.enabled = server.enabled;
				saved = await api.patch<Server>(`/api/v1/servers/${server.id}`, body);
			} else {
				body.enabled = true;
				saved = await api.post<Server>('/api/v1/servers', body);
			}
			onsaved(saved);
		} catch (err) {
			if (err instanceof ApiError && err.status === 422) {
				const t = (err.body as { test?: TestResult } | null)?.test;
				if (t) test = t;
			}
			error = errorText(err);
		} finally {
			saving = false;
		}
	}
</script>

<form class="space-y-5" onsubmit={save} novalidate>
	<fieldset class="space-y-2">
		<legend class="label">Platform</legend>
		{#if editing}
			<p class="text-sm text-fg">
				{providerLabel(server?.provider)}
				<span class="text-subtle">· The platform of an existing server cannot be changed.</span>
			</p>
		{:else}
			<div class="grid grid-cols-2 gap-2 sm:grid-cols-5">
				{#each [['', 'Auto-detect'], ['emby', 'Emby'], ['jellyfin', 'Jellyfin'], ['plex', 'Plex'], ['silo', 'Silo']] as [value, label] (value)}
					<label
						class="flex cursor-pointer items-center gap-2 rounded-md border px-3 py-2 text-sm transition-colors {provider === value
							? 'border-accent bg-accent-soft text-fg'
							: 'border-line-strong text-muted hover:bg-hover'}"
					>
						<input type="radio" name="provider-{uid}" {value} bind:group={provider} class="checkbox" />
						{#if value}<ServiceLogo kind={value} />{/if}{label}
					</label>
				{/each}
			</div>
			{#if !provider}
				<p class="help">Waywatch identifies the platform from the server's public system information.</p>
			{/if}
		{/if}
	</fieldset>

	<div class="grid gap-4 sm:grid-cols-2">
		<div class="sm:col-span-2">
			<label class="label" for="url-{uid}">Server address</label>
			<input
				id="url-{uid}"
				class="input font-mono"
				type="url"
				inputmode="url"
				autocomplete="off"
				spellcheck="false"
				placeholder={effectiveProvider === 'plex' ? 'http://192.168.1.20:32400' : 'http://192.168.1.20:8096'}
				bind:value={url}
				aria-invalid={fieldErrors.url ? 'true' : undefined}
				aria-describedby="url-{uid}-help"
			/>
			<p id="url-{uid}-help" class="help {fieldErrors.url ? 'text-bad!' : ''}">
				{fieldErrors.url ?? 'The address you open the server’s web interface with. Inside Docker, “localhost” is the Waywatch container itself.'}
			</p>
		</div>

		<div class="sm:col-span-2">
			<label class="label" for="key-{uid}">{effectiveProvider === 'plex' ? 'Plex token (X-Plex-Token)' : 'API key'}</label>
			<div class="flex gap-2">
				<input
					id="key-{uid}"
					class="input font-mono"
					type={showKey ? 'text' : 'password'}
					autocomplete="off"
					spellcheck="false"
					placeholder={editing ? 'Leave blank to keep the stored key' : ''}
					bind:value={apiKey}
					aria-invalid={fieldErrors.apiKey ? 'true' : undefined}
					aria-describedby="key-{uid}-help"
				/>
				<button type="button" class="btn btn-icon" onclick={() => (showKey = !showKey)} aria-pressed={showKey}>
					<Icon name={showKey ? 'eye-off' : 'eye'} />
					<span class="sr-only">{showKey ? 'Hide' : 'Show'} API key</span>
				</button>
			</div>
			<p id="key-{uid}-help" class="help {fieldErrors.apiKey ? 'text-bad!' : ''}">
				{fieldErrors.apiKey ??
					(editing
						? 'The stored key is encrypted and never shown. Enter a new key only to replace it.'
						: 'Stored encrypted. Waywatch never shows it again.')}
			</p>
			{#if effectiveProvider}
				<details class="mt-2 rounded-md border border-line bg-raised px-3 py-2 text-sm">
					<summary class="cursor-pointer text-muted">{effectiveProvider === 'plex' ? 'How to find your Plex token' : `How to create a ${providerLabel(effectiveProvider)} API key`}</summary>
					<ol class="mt-2 list-decimal space-y-1 pl-5 text-muted">
						{#each KEY_HELP[effectiveProvider] as step, i (i)}<li>{step}</li>{/each}
					</ol>
				</details>
			{:else}
				<details class="mt-2 rounded-md border border-line bg-raised px-3 py-2 text-sm">
					<summary class="cursor-pointer text-muted">How to create an API key</summary>
					<div class="mt-2 space-y-2 text-muted">
						{#each Object.entries(KEY_HELP) as [k, steps] (k)}
							<div>
								<p class="font-medium text-fg">{providerLabel(k)}</p>
								<p>{steps.join(' ')}</p>
							</div>
						{/each}
					</div>
				</details>
			{/if}
		</div>

		{#if effectiveProvider === 'silo'}
			<div class="sm:col-span-2">
				<p class="label">Administrator API key (optional)</p>
				{#if editing}
					<select id="admin-key-mode-{uid}" aria-label="Administrator API key action" class="input" bind:value={adminKeyMode}>
						<option value="keep">Leave as it is</option>
						<option value="replace">Add or replace the key</option>
						<option value="remove">Remove the key</option>
					</select>
				{/if}
				{#if !editing || adminKeyMode === 'replace'}
					<label class="label" for="admin-key-{uid}">Unscoped administrator key</label>
					<input id="admin-key-{uid}" class="input font-mono" type="password" autocomplete="new-password" spellcheck="false" bind:value={adminApiKey} aria-invalid={fieldErrors.adminApiKey ? 'true' : undefined} />
					{#if fieldErrors.adminApiKey}<p class="help text-bad!">{fieldErrors.adminApiKey}</p>{/if}
				{/if}
				<p class="help">For libraries, scheduled tasks, activity logs, backdrops and title logos, optionally supply a separate unscoped key from a Silo administrator. It has full administrator authority; Waywatch uses it only for these reads and stores it encrypted. Keep the scoped monitoring key above for push updates.</p>
			</div>
		{/if}

		<div class="sm:col-span-2">
			<label class="label" for="name-{uid}">Display name {#if !editing}<span class="font-normal text-subtle">(optional)</span>{/if}</label>
			<input
				id="name-{uid}"
				class="input"
				maxlength="100"
				placeholder={editing ? '' : 'Defaults to the server’s own name'}
				bind:value={name}
				aria-invalid={fieldErrors.name ? 'true' : undefined}
			/>
			{#if fieldErrors.name}<p class="help text-bad!">{fieldErrors.name}</p>{/if}
		</div>

		{#each [{ key: 'streams', label: 'Maximum streams' }, { key: 'transcodes', label: 'Maximum video transcodes' }] as const as f (f.key)}
			<div>
				<label class="label" for="max-{f.key}-{uid}">{f.label} <span class="font-normal text-subtle">(optional)</span></label>
				<input
					id="max-{f.key}-{uid}"
					class="input"
					type="number"
					min="0"
					max="10000"
					placeholder="No limit"
					bind:value={max[f.key]}
					aria-invalid={fieldErrors.limits ? 'true' : undefined}
					aria-describedby="max-{uid}-help"
				/>
			</div>
		{/each}
		<p id="max-{uid}-help" class="help -mt-3! sm:col-span-2 {fieldErrors.limits ? 'text-bad!' : ''}">
			{fieldErrors.limits ?? 'What this server can carry at once, for the Stream slots widget on the Overview. Waywatch does not stop or block streams because of it.'}
		</p>
	</div>

	<div class="rounded-md border border-line">
		<button
			type="button"
			class="flex w-full items-center justify-between px-3 py-2 text-left text-sm text-muted hover:text-fg"
			aria-expanded={advanced}
			aria-controls="adv-{uid}"
			onclick={() => (advanced = !advanced)}
		>
			Advanced TLS options
			<Icon name={advanced ? 'chevron-up' : 'chevron-down'} />
		</button>
		{#if advanced}
			<div id="adv-{uid}" class="space-y-4 border-t border-line px-3 py-3">
				<div>
					<label class="label" for="ca-{uid}">Trusted CA certificate (PEM)</label>
					{#if editing && server?.has_ca_cert}
						<div class="mb-2 flex flex-wrap gap-3 text-sm" role="radiogroup" aria-label="Stored CA certificate">
							<label class="flex items-center gap-1.5"><input type="radio" class="checkbox" value="keep" bind:group={caMode} /> Keep stored certificate</label>
							<label class="flex items-center gap-1.5"><input type="radio" class="checkbox" value="replace" bind:group={caMode} /> Replace</label>
							<label class="flex items-center gap-1.5"><input type="radio" class="checkbox" value="remove" bind:group={caMode} /> Remove</label>
						</div>
					{/if}
					{#if !(editing && server?.has_ca_cert) || caMode === 'replace'}
						<textarea
							id="ca-{uid}"
							class="textarea"
							rows="4"
							spellcheck="false"
							placeholder="-----BEGIN CERTIFICATE-----"
							bind:value={caPem}
						></textarea>
						<p class="help">For servers using a certificate from your own certificate authority.</p>
					{/if}
				</div>
				<div>
					<label class="flex items-start gap-2 text-sm">
						<input type="checkbox" class="checkbox mt-0.5" bind:checked={tlsSkip} />
						<span>
							<span class="font-medium text-fg">Skip TLS certificate verification</span>
							<span class="block text-muted">Not recommended.</span>
						</span>
					</label>
					{#if tlsSkip}
						<Notice kind="warn" class="mt-2" title="Certificate verification disabled">
							Waywatch will accept any certificate from this server, so a device in the network path could
							impersonate it and capture the API key. Prefer adding your CA certificate above.
						</Notice>
					{/if}
				</div>
			</div>
		{/if}
	</div>

	<div>
		<label class="label" for="ldb-{uid}">Local database (file path, or a PostgreSQL URL for Silo) <span class="font-normal text-subtle">(optional)</span></label>
		<div class="flex gap-2">
			<input
				id="ldb-{uid}"
				class="input font-mono"
				type={localDbIsUrl ? 'password' : 'text'}
				autocomplete="off"
				spellcheck="false"
				placeholder={localDbSecretSaved
					? `A connection is saved${server?.local_db_redacted ? ` (${server.local_db_redacted})` : ''}`
					: '/media-db/library.db or postgres://user:password@host:5432/silo'}
				bind:value={localDb}
				aria-describedby="ldb-{uid}-help"
			/>
			{#if localDbSecretSaved}
				<button
					type="button"
					class="btn"
					onclick={() => {
						localDbSecretSaved = false;
						localDb = '';
						localDbResult = null;
					}}>Remove</button
				>
			{/if}
			{#if editing}
				<button type="button" class="btn" onclick={testLocalDb} disabled={localDbTesting}>
					{localDbTesting ? 'Testing…' : 'Test'}
				</button>
			{/if}
		</div>
		<p id="ldb-{uid}-help" class="help">
			Path inside the Waywatch container to the media server's own SQLite database, mounted read-only, or for Silo a
			PostgreSQL URL for a read-only role. A URL contains a password, so it is stored encrypted and never shown
			again. Speeds up library scans, users and history import; live sessions still use the API. Falls back to the
			API if the database cannot be read.
		</p>
		{#if localDbResult}
			<p class="help {localDbResult.ok ? 'text-ok!' : 'text-bad!'}" aria-live="polite">
				{localDbResult.message}{localDbResult.ok && localDbResult.tables_found ? ` (${localDbResult.tables_found} tables)` : ''}
			</p>
		{/if}
	</div>

	{#if error}
		<Notice kind="bad" title={error.message} hint={error.hint} />
	{/if}

	{#if test}
		<section class="space-y-3" aria-live="polite">
			<div class="flex items-center gap-2">
				<h3 class="text-sm font-semibold">Connection test</h3>
				{#if test.ok}
					<span class="badge text-ok">Passed</span>
				{:else}
					<span class="badge text-bad">Failed</span>
				{/if}
				{#if test.detected && test.provider}
					<span class="text-xs text-muted">Detected {providerLabel(test.provider)}</span>
				{/if}
			</div>
			<TestSteps steps={test.steps} />
			{#if test.ok && test.capabilities}
				<CapabilityMatrix capabilities={test.capabilities} />
				<p class="text-xs text-subtle">
					Features marked unavailable or plugin missing are hidden in Waywatch for this server instead of
					appearing broken.
				</p>
			{/if}
		</section>
	{/if}

	<div class="flex flex-wrap items-center justify-end gap-2 border-t border-line pt-4">
		{#if oncancel}
			<button type="button" class="btn btn-ghost" onclick={oncancel}>Cancel</button>
		{/if}
		<button type="button" class="btn" onclick={runTest} disabled={testing || saving}>
			<Icon name="signal" size={14} />
			{testing ? 'Testing…' : 'Test connection'}
		</button>
		<button type="submit" class="btn btn-primary" disabled={testing || saving}>
			{saving ? 'Saving…' : (submitLabel ?? (editing ? 'Save changes' : 'Save server'))}
		</button>
	</div>
</form>
