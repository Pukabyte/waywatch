<script lang="ts">
	// Add or edit an integration. The settings form is built from the kind's
	// field list returned by the API. Secret values are never shown: a stored
	// secret can be kept (leave blank), replaced or cleared. "Test" checks the
	// settings once without saving them.
	import { api, errorText } from '../../api.ts';
	import {
		buildInput,
		formFrom,
		groupByCategory,
		MAX_INTERVAL,
		MIN_INTERVAL,
		newForm,
		statRows,
		type Integration,
		type IntegrationField,
		type IntegrationForm,
		type IntegrationKind,
		type KindsResponse,
		type TestResult
	} from '../../integrations.ts';
	import { toast } from '../../toast.svelte.ts';
	import ServiceLogo from '../ServiceLogo.svelte';
	import Dialog from '../Dialog.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';

	interface Props {
		open: boolean;
		/** The integration to edit; null adds a new one. */
		integration: Integration | null;
		catalogue: KindsResponse;
		onsaved?: (it: Integration) => void;
	}
	let { open = $bindable(), integration, catalogue, onsaved }: Props = $props();

	let form = $state<IntegrationForm>(newForm(null));
	let reveal = $state<Record<string, boolean>>({});
	let touched = $state(false);
	let busy = $state(false);
	let testing = $state(false);
	let test = $state<TestResult | null>(null);
	let saveError = $state<{ message: string; hint: string } | null>(null);
	const uid = `int-${Math.random().toString(36).slice(2, 8)}`;

	const kinds = $derived(catalogue.kinds);
	const groups = $derived(groupByCategory(kinds, (k) => k.category));
	const kind = $derived<IntegrationKind | null>(kinds.find((k) => k.kind === form.kind) ?? null);
	const stored = $derived(new Set(integration?.secret_fields ?? []));
	const built = $derived(kind ? buildInput(form, kind, integration) : null);
	const errors = $derived(touched && built ? built.errors : {});
	const testRows = $derived(test?.result ? statRows(test.result.stats, kind, catalogue.stats) : []);

	// Reset the form each time the dialog opens.
	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			const k = integration ? (kinds.find((x) => x.kind === integration.kind) ?? null) : null;
			form = integration ? formFrom(integration, k) : newForm(null);
			reveal = {};
			touched = false;
			saveError = null;
			test = null;
		}
		wasOpen = open;
	});

	function chooseKind(k: IntegrationKind) {
		if (integration) return;
		const fresh = newForm(k);
		const prev = kinds.find((x) => x.kind === form.kind);
		const keepName = form.name.trim() && form.name !== newForm(prev ?? null).name;
		form = { ...fresh, name: keepName ? form.name : fresh.name, url: k.fixed_url ?? (prev?.fixed_url ? '' : form.url) };
		test = null;
	}

	function textValue(key: string): string {
		const v = form.values[key];
		return typeof v === 'string' ? v : '';
	}

	async function runTest() {
		touched = true;
		if (!kind || !built) return;
		// Name and interval do not matter for a test; everything else must be valid.
		const blocking = Object.keys(built.errors).filter((k) => k !== 'name' && k !== 'interval');
		if (blocking.length) return;
		testing = true;
		test = null;
		try {
			const body = { ...built.input, name: built.input.name || kind.name, poll_interval_seconds: 60, id: integration?.id ?? 0 };
			test = await api.post<TestResult>('/api/v1/integrations/test', body);
		} catch (err) {
			const t = errorText(err);
			test = { ok: false, duration_ms: 0, error: t.hint ? `${t.message} ${t.hint}` : t.message };
		} finally {
			testing = false;
		}
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		saveError = null;
		if (!kind || !built || Object.keys(built.errors).length) return;
		busy = true;
		try {
			const saved = integration
				? await api.patch<Integration>(`/api/v1/integrations/${integration.id}`, built.input)
				: await api.post<Integration>('/api/v1/integrations', built.input);
			toast(integration ? `${saved.name} saved.` : `${saved.name} added.${saved.enabled ? ' Checking it now.' : ''}`);
			open = false;
			onsaved?.(saved);
		} catch (err) {
			saveError = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

{#snippet fieldInput(f: IntegrationField)}
	{@const id = `${uid}-${f.key}`}
	{@const err = errors[f.key]}
	{@const describedBy = `${id}-help${err ? ` ${id}-err` : ''}`}
	{#if f.type === 'bool'}
		<label class="flex items-start gap-2 text-sm">
			<input
				{id}
				type="checkbox"
				class="checkbox mt-0.5"
				checked={form.values[f.key] === true}
				onchange={(e) => (form.values[f.key] = e.currentTarget.checked)}
				aria-describedby="{id}-help"
			/>
			<span>
				<span class="font-medium text-fg">{f.label}</span>
				<span id="{id}-help" class="block text-xs text-subtle">{f.description}</span>
			</span>
		</label>
	{:else}
		<div>
			<label class="label" for={id}>
				{f.label}{#if f.required}<span class="text-subtle">&nbsp;(required)</span>{/if}
				{#if f.secret}
					<span class="ml-1 inline-flex items-center gap-0.5 text-subtle" title="Stored encrypted and never shown again">
						<Icon name="lock" size={11} /><span aria-hidden="true">encrypted</span><span class="sr-only">, stored encrypted</span>
					</span>
				{/if}
			</label>
			{#if f.secret}
				{@const isStored = stored.has(f.key)}
				{@const clearing = !!form.clear[f.key]}
				<div class="flex gap-2">
					<input
						{id}
						class="input font-mono"
						type={reveal[f.key] ? 'text' : 'password'}
						autocomplete="off"
						spellcheck="false"
						placeholder={isStored && !clearing ? 'Saved — leave blank to keep' : ''}
						value={form.secrets[f.key] ?? ''}
						oninput={(e) => (form.secrets[f.key] = e.currentTarget.value)}
						aria-invalid={err ? 'true' : undefined}
						aria-describedby={describedBy}
					/>
					<button
						type="button"
						class="btn btn-icon"
						onclick={() => (reveal[f.key] = !reveal[f.key])}
						aria-pressed={!!reveal[f.key]}
						title={reveal[f.key] ? 'Hide what you typed' : 'Show what you typed'}
					>
						<Icon name={reveal[f.key] ? 'eye-off' : 'eye'} />
						<span class="sr-only">{reveal[f.key] ? 'Hide' : 'Show'} {f.label}</span>
					</button>
				</div>
				<p id="{id}-help" class="help">
					{#if isStored && !clearing}<span class="font-medium text-muted">Saved — leave blank to keep.</span>{/if}
					{f.description}
				</p>
				{#if isStored && !f.required}
					<label class="mt-1 flex items-center gap-2 text-xs text-muted">
						<input type="checkbox" class="checkbox" checked={clearing} onchange={(e) => (form.clear[f.key] = e.currentTarget.checked)} />
						Clear the saved value{#if (form.secrets[f.key] ?? '').trim()}{' (the new value you typed replaces it)'}{/if}
					</label>
				{/if}
			{:else}
				<input
					{id}
					class="input {f.type === 'int' ? 'num max-w-40' : ''}"
					inputmode={f.type === 'int' ? 'numeric' : undefined}
					autocomplete="off"
					spellcheck="false"
					value={textValue(f.key)}
					oninput={(e) => (form.values[f.key] = e.currentTarget.value)}
					placeholder={f.placeholder ?? ''}
					aria-invalid={err ? 'true' : undefined}
					aria-describedby={describedBy}
				/>
				<p id="{id}-help" class="help">{f.description}</p>
			{/if}
			{#if err}<p id="{id}-err" class="help text-bad!">{err}</p>{/if}
		</div>
	{/if}
{/snippet}

<Dialog
	bind:open
	title={integration ? `Edit ${integration.name}` : 'Add an integration'}
	description={integration
		? `${kind?.name ?? integration.kind} integration. The type cannot be changed.`
		: 'A service Waywatch checks periodically. Nothing runs while an integration is disabled.'}
	size="lg"
>
	<form id="{uid}-form" class="space-y-5" onsubmit={save} novalidate>
		{#if !integration}
			<fieldset class="space-y-3">
				<legend class="label">Type</legend>
				{#each groups as g (g.category)}
					<div>
						<p class="eyebrow mb-1.5">{g.label}</p>
						<div class="grid gap-2 sm:grid-cols-2">
							{#each g.items as k (k.kind)}
								<label
									class="flex cursor-pointer items-start gap-2 rounded-md border px-3 py-2 text-sm hover:bg-hover {form.kind === k.kind
										? 'border-accent bg-accent-soft'
										: 'border-line'}"
								>
									<input type="radio" name="{uid}-kind" class="mt-0.5" value={k.kind} checked={form.kind === k.kind} onchange={() => chooseKind(k)} />
									<ServiceLogo kind={k.kind} size={22} />
									<span class="min-w-0">
										<span class="block font-medium text-fg">{k.name}</span>
										<span class="block text-xs text-subtle">{k.description}</span>
									</span>
								</label>
							{/each}
						</div>
					</div>
				{/each}
				{#if touched && !kind}<p class="help text-bad!">Choose a type.</p>{/if}
			</fieldset>
		{/if}

		{#if kind}
			{#if !kind.verified}
				<Notice kind="info">
					Built from {kind.name}’s published API documentation; not yet verified against a live instance. Use
					<span class="font-medium text-fg">Test</span> to confirm it reads your service correctly.
				</Notice>
			{/if}
			{#if kind.docs}<p class="text-sm text-muted">{kind.docs}</p>{/if}

			<div class="grid gap-4 sm:grid-cols-2">
				<div>
					<label class="label" for="{uid}-name">Name</label>
					<input id="{uid}-name" class="input" maxlength="100" bind:value={form.name} aria-invalid={errors.name ? 'true' : undefined} />
					{#if errors.name}<p class="help text-bad!">{errors.name}</p>{/if}
				</div>
				<div>
					<label class="label" for="{uid}-interval">Check every (seconds)</label>
					<input
						id="{uid}-interval"
						class="input num max-w-40"
						inputmode="numeric"
						bind:value={form.interval}
						aria-invalid={errors.interval ? 'true' : undefined}
						aria-describedby="{uid}-interval-help"
					/>
					<p id="{uid}-interval-help" class="help {errors.interval ? 'text-bad!' : ''}">
						{errors.interval ?? `${MIN_INTERVAL} to ${MAX_INTERVAL}. Failing checks back off up to 15 minutes.`}
					</p>
				</div>
			</div>

			{#if kind.fixed_url}
				<p class="text-sm text-muted">Address: <span class="font-mono text-fg">{kind.fixed_url}</span></p>
			{:else}
				<div>
					<label class="label" for="{uid}-url">Address</label>
					<input
						id="{uid}-url"
						class="input font-mono"
						type="url"
						autocomplete="off"
						spellcheck="false"
						placeholder={kind.url_placeholder}
						bind:value={form.url}
						aria-invalid={errors.url ? 'true' : undefined}
						aria-describedby="{uid}-url-help"
					/>
					<p id="{uid}-url-help" class="help {errors.url ? 'text-bad!' : ''}">
						{errors.url ?? 'Base URL as you open it in a browser, including any URL base / reverse-proxy path.'}
					</p>
				</div>
			{/if}

			{#if kind.fields.length}
				<fieldset class="space-y-4">
					<legend class="eyebrow mb-2">Connection</legend>
					{#each kind.fields as f (f.key)}
						{@render fieldInput(f)}
					{/each}
				</fieldset>
			{/if}

			{#if !kind.fixed_url}
				<details class="rounded-md border border-line px-3 py-2" open={form.tlsSkipVerify || form.caCertTouched}>
					<summary class="cursor-pointer text-sm font-medium text-muted">TLS options</summary>
					<div class="mt-3 space-y-3">
						<div>
							<label class="label" for="{uid}-ca">Custom CA certificate (PEM)</label>
							<textarea
								id="{uid}-ca"
								class="textarea min-h-20 font-mono text-xs"
								rows="4"
								spellcheck="false"
								placeholder={integration?.has_ca_cert && !form.caCertTouched ? 'A certificate is saved. Paste a new one to replace it.' : '-----BEGIN CERTIFICATE-----'}
								value={form.caCertPem}
								oninput={(e) => {
									form.caCertPem = e.currentTarget.value;
									form.caCertTouched = true;
								}}
							></textarea>
							<p class="help">For services behind a private certificate authority. Preferred over turning verification off.</p>
							{#if integration?.has_ca_cert}
								<label class="mt-1 flex items-center gap-2 text-xs text-muted">
									<input
										type="checkbox"
										class="checkbox"
										checked={form.caCertTouched && !form.caCertPem.trim()}
										onchange={(e) => {
											form.caCertTouched = e.currentTarget.checked;
											if (e.currentTarget.checked) form.caCertPem = '';
										}}
									/>
									Remove the saved certificate
								</label>
							{/if}
						</div>
						<label class="flex items-start gap-2 text-sm">
							<input type="checkbox" class="checkbox mt-0.5" bind:checked={form.tlsSkipVerify} />
							<span>
								<span class="font-medium text-fg">Do not verify the TLS certificate</span>
								<span class="block text-xs text-subtle">Only for self-signed certificates on a trusted network. Anyone in the path could read the credentials.</span>
							</span>
						</label>
						{#if form.tlsSkipVerify}
							<Notice kind="warn">Certificate verification is off for this integration.</Notice>
						{/if}
					</div>
				</details>
			{/if}

			<label class="flex items-center gap-2 text-sm">
				<input type="checkbox" class="checkbox" bind:checked={form.enabled} />
				Enabled — check it every {form.interval || '…'} seconds
			</label>

			{#if test}
				{#if test.ok && test.result}
					<Notice
						kind={test.result.health === 'ok' ? 'ok' : 'warn'}
						title="Connected to {test.result.product || kind.name}{test.result.version ? ` ${test.result.version}` : ''} in {test.duration_ms} ms"
					>
						{#if test.result.message}<p>{test.result.message}</p>{/if}
						{#if testRows.length}
							<dl class="mt-1 grid grid-cols-2 gap-x-4 gap-y-0.5 text-xs sm:grid-cols-3">
								{#each testRows as r (r.key)}
									<div class="flex justify-between gap-2"><dt>{r.label}</dt><dd class="num text-fg">{r.value}</dd></div>
								{/each}
							</dl>
						{/if}
						{#if test.result.issues.length}
							<ul class="mt-1 list-disc pl-4 text-xs">
								{#each test.result.issues.slice(0, 5) as iss, i (i)}<li>{iss.source ? `${iss.source}: ` : ''}{iss.message}</li>{/each}
							</ul>
						{/if}
					</Notice>
				{:else}
					<Notice kind="bad" title="The test failed">{test.error}</Notice>
				{/if}
			{/if}
		{/if}

		{#if saveError}<Notice kind="bad" title={saveError.message} hint={saveError.hint} />{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="button" class="btn" disabled={!kind || testing || busy} onclick={runTest}>
			<Icon name="zap" size={14} /> {testing ? 'Testing…' : 'Test'}
		</button>
		<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={busy || !kind}>
			{busy ? 'Saving…' : integration ? 'Save' : 'Add integration'}
		</button>
	{/snippet}
</Dialog>
