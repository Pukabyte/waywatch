<script lang="ts">
	// Create or edit a channel. The settings form is built from the kind's
	// field list returned by the API. Secret values are never shown: a stored
	// secret can be kept (leave blank), replaced or cleared.
	import { api, errorText } from '../../api.ts';
	import {
		browserTimeZone,
		buildChannelInput,
		channelFormFrom,
		newChannelForm,
		timeZoneOptions,
		UNVERIFIED_KINDS,
		type Channel,
		type ChannelFieldSpec,
		type ChannelForm,
		type ChannelKindInfo
	} from '../../notifications.ts';
	import { notifyData } from '../../notify-data.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import { humanize } from '../../format.ts';
	import ServiceLogo from '../ServiceLogo.svelte';
	import Dialog from '../Dialog.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';

	interface Props {
		open: boolean;
		/** The channel to edit; null creates a new one. */
		channel: Channel | null;
		onsaved?: (ch: Channel) => void;
	}
	let { open = $bindable(), channel, onsaved }: Props = $props();

	const tz = browserTimeZone();
	let form = $state<ChannelForm>(newChannelForm(null, tz));
	let reveal = $state<Record<string, boolean>>({});
	let touched = $state(false);
	let busy = $state(false);
	let saveError = $state<{ message: string; hint: string } | null>(null);
	const uid = `ch-${Math.random().toString(36).slice(2, 8)}`;

	const kinds = $derived(notifyData.kinds.data ?? []);
	const kind = $derived<ChannelKindInfo | null>(notifyData.kind(form.kind));
	const zones = $derived(timeZoneOptions([form.quiet.timezone, tz]));
	const stored = $derived(new Set(channel?.secret_fields ?? []));
	const built = $derived(kind ? buildChannelInput(form, kind, channel) : null);
	const errors = $derived(touched && built ? built.errors : {});

	// Reset the form each time the dialog opens.
	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			const k = channel ? notifyData.kind(channel.kind) : null;
			form = channel ? channelFormFrom(channel, k, tz) : newChannelForm(null, tz);
			reveal = {};
			touched = false;
			saveError = null;
		}
		wasOpen = open;
	});

	function chooseKind(k: ChannelKindInfo) {
		if (!k.available || channel) return;
		const fresh = newChannelForm(k, tz);
		// Keep a name the user already typed.
		const keepName = form.name.trim() && form.name !== notifyData.kindName(form.kind);
		form = { ...fresh, name: keepName ? form.name : fresh.name, quiet: form.quiet };
	}

	function label(key: string): string {
		return humanize(key)
			.replace(/\burl\b/gi, 'URL')
			.replace(/\bapi\b/gi, 'API')
			.replace(/\bid\b/gi, 'ID')
			.replace(/\bsmtp\b/gi, 'SMTP');
	}

	function textValue(key: string): string {
		const v = form.values[key];
		return typeof v === 'string' ? v : '';
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		saveError = null;
		if (!kind || !built || Object.keys(built.errors).length) return;
		busy = true;
		try {
			const saved = channel
				? await api.patch<Channel>(`/api/v1/notifications/channels/${channel.id}`, built.input)
				: await api.post<Channel>('/api/v1/notifications/channels', built.input);
			toast(channel ? `Channel “${saved.name}” saved.` : `Channel “${saved.name}” created.`);
			open = false;
			void notifyData.loadChannels();
			onsaved?.(saved);
		} catch (err) {
			saveError = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

{#snippet fieldInput(f: ChannelFieldSpec)}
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
				<span class="font-medium text-fg">{label(f.key)}</span>
				<span id="{id}-help" class="block text-xs text-subtle">{f.description}</span>
			</span>
		</label>
	{:else}
		<div>
			<label class="label" for={id}>
				{label(f.key)}{#if f.required}<span class="text-subtle">&nbsp;(required)</span>{/if}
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
						<span class="sr-only">{reveal[f.key] ? 'Hide' : 'Show'} {label(f.key)}</span>
					</button>
				</div>
				<p id="{id}-help" class="help">
					{#if isStored && !clearing}<span class="font-medium text-muted">Saved — leave blank to keep.</span>{/if}
					{f.description}
				</p>
				{#if isStored}
					<label class="mt-1 flex items-center gap-2 text-xs text-muted">
						<input
							type="checkbox"
							class="checkbox"
							checked={clearing}
							onchange={(e) => (form.clear[f.key] = e.currentTarget.checked)}
						/>
						Clear the saved value{#if (form.secrets[f.key] ?? '').trim()}{' (the new value you typed replaces it)'}{/if}
					</label>
				{/if}
			{:else if f.type === 'enum'}
				<select
					{id}
					class="select"
					value={textValue(f.key)}
					onchange={(e) => (form.values[f.key] = e.currentTarget.value)}
					aria-describedby={describedBy}
				>
					{#each f.options ?? [] as opt (String(opt))}
						<option value={String(opt)}>{opt === '' ? 'None' : String(opt)}</option>
					{/each}
				</select>
				<p id="{id}-help" class="help">{f.description}</p>
			{:else if f.type === 'string_list'}
				<textarea
					{id}
					class="textarea min-h-16"
					rows="3"
					value={textValue(f.key)}
					oninput={(e) => (form.values[f.key] = e.currentTarget.value)}
					aria-invalid={err ? 'true' : undefined}
					aria-describedby={describedBy}
				></textarea>
				<p id="{id}-help" class="help">{f.description}. One per line or separated by commas.</p>
			{:else}
				<input
					{id}
					class="input {f.type === 'int' ? 'num max-w-40' : ''}"
					inputmode={f.type === 'int' ? 'numeric' : undefined}
					autocomplete="off"
					value={textValue(f.key)}
					oninput={(e) => (form.values[f.key] = e.currentTarget.value)}
					placeholder={f.default !== undefined && f.default !== '' ? String(f.default) : ''}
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
	title={channel ? `Edit channel “${channel.name}”` : 'New channel'}
	description={channel ? `${notifyData.kindName(channel.kind)} channel. The type cannot be changed.` : 'Where notifications are delivered.'}
	size="lg"
>
	{#if notifyData.kinds.error}
		<ErrorState error={notifyData.kinds.error} what="channel types" />
	{:else}
		<form id="{uid}-form" class="space-y-5" onsubmit={save} novalidate>
			{#if !channel}
				<fieldset>
					<legend class="label">Type</legend>
					<div class="grid gap-2 sm:grid-cols-2">
						{#each kinds as k (k.kind)}
							<label
								class="flex items-start gap-2 rounded-md border px-3 py-2 text-sm {k.available
									? 'cursor-pointer hover:bg-hover ' + (form.kind === k.kind ? 'border-accent bg-accent-soft' : 'border-line')
									: 'cursor-not-allowed border-dashed border-line opacity-70'}"
							>
								<input
									type="radio"
									name="{uid}-kind"
									class="mt-0.5"
									value={k.kind}
									checked={form.kind === k.kind}
									disabled={!k.available}
									onchange={() => chooseKind(k)}
									aria-describedby={k.available ? undefined : `${uid}-kind-${k.kind}`}
								/>
								<ServiceLogo kind={k.kind} size={20} />
								<span class="min-w-0">
									<span class="block font-medium {k.available ? 'text-fg' : 'text-muted'}">{k.name}</span>
									{#if !k.available}
										<span id="{uid}-kind-{k.kind}" class="block text-xs text-subtle">
											<span class="font-medium">Unavailable.</span>
											{k.reason}
										</span>
									{/if}
								</span>
							</label>
						{/each}
					</div>
					{#if touched && !kind}<p class="help text-bad!">Choose a channel type.</p>{/if}
				</fieldset>
			{/if}

			{#if kind}
				<div>
					<label class="label" for="{uid}-name">Name</label>
					<input
						id="{uid}-name"
						class="input"
						maxlength="100"
						bind:value={form.name}
						aria-invalid={errors.name ? 'true' : undefined}
					/>
					{#if errors.name}<p class="help text-bad!">{errors.name}</p>{/if}
				</div>

				{#if kind.docs}<p class="text-sm text-muted">{kind.docs}</p>{/if}
				{#if UNVERIFIED_KINDS.includes(kind.kind)}
					<Notice kind="info">
						This {kind.name} message format follows the service’s published documentation but has not yet been
						checked against the live service. Send a test message to confirm it looks right.
					</Notice>
				{/if}

				{#if kind.fields.length}
					<fieldset class="space-y-4">
						<legend class="eyebrow mb-2">Settings</legend>
						{#each kind.fields as f (f.key)}
							{@render fieldInput(f)}
						{/each}
					</fieldset>
				{:else}
					<p class="text-sm text-muted">This channel type has no settings.</p>
				{/if}

				<fieldset class="space-y-3 rounded-md border border-line p-3">
					<legend class="px-1 text-xs font-medium text-muted">Quiet hours</legend>
					<label class="flex items-center gap-2 text-sm">
						<input type="checkbox" class="checkbox" bind:checked={form.quiet.enabled} />
						Suppress notifications during a daily window
					</label>
					{#if form.quiet.enabled}
						<div class="grid gap-3 sm:grid-cols-3">
							<div>
								<label class="label" for="{uid}-qs">From</label>
								<input id="{uid}-qs" type="time" class="input num" bind:value={form.quiet.start} required />
							</div>
							<div>
								<label class="label" for="{uid}-qe">Until</label>
								<input id="{uid}-qe" type="time" class="input num" bind:value={form.quiet.end} required />
							</div>
							<div>
								<label class="label" for="{uid}-qz">Time zone</label>
								<select id="{uid}-qz" class="select" bind:value={form.quiet.timezone}>
									{#each zones as z (z)}<option value={z}>{z}</option>{/each}
								</select>
							</div>
						</div>
						{#if errors.quiet}<p class="help text-bad!">{errors.quiet}</p>{/if}
						<p class="help">
							An end earlier than the start runs overnight. Suppressed notifications are logged and not sent later. Rules
							can bypass quiet hours.
						</p>
					{/if}
				</fieldset>

				<label class="flex items-center gap-2 text-sm">
					<input type="checkbox" class="checkbox" bind:checked={form.enabled} />
					Enabled
				</label>
			{/if}

			{#if saveError}<Notice kind="bad" title={saveError.message} hint={saveError.hint} />{/if}
		</form>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={busy || !kind}>
			{busy ? 'Saving…' : channel ? 'Save channel' : 'Create channel'}
		</button>
	{/snippet}
</Dialog>
