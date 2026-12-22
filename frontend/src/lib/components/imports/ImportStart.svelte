<script lang="ts">
	// First wizard step: choose a source, then upload a file or read from a server.
	import { untrack } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { formatBytes, providerLabel } from '../../format.ts';
	import { browserTimeZone, uploadFile, type Import, type ImportKind, type SourcesResponse } from '../../imports.ts';
	import { preselectedSource } from '../../onboarding.ts';
	import ServiceLogo from '../ServiceLogo.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import TimeZoneSelect from './TimeZoneSelect.svelte';

	interface Props {
		sources: SourcesResponse;
		/** A ?source= value to preselect; ignored unless it is a known source id. */
		initialSource?: string | null;
		oncreated: (imp: Import) => void;
	}
	let { sources, initialSource = null, oncreated }: Props = $props();

	// Read once: the page only passes ?source= when it opens the start screen.
	let kind = $state<ImportKind | ''>(
		untrack(() => (preselectedSource(initialSource, sources.sources.map((s) => s.kind)) as ImportKind | null) ?? '')
	);
	let file = $state<File | null>(null);
	let serverId = $state<number | null>(null);
	let timeZone = $state(browserTimeZone());
	let since = $state('');
	let busy = $state(false);
	let uploadPct = $state<number | null>(null);
	let error = $state<{ message: string; hint: string } | null>(null);
	let ctrl: AbortController | null = null;

	const source = $derived(sources.sources.find((s) => s.kind === kind) ?? null);
	const server = $derived(sources.servers.find((s) => s.id === serverId) ?? null);
	// Playback Reporting stores local times; Silo and Plex record UTC.
	const pullNeedsZone = $derived(!!server && server.provider !== 'silo' && server.provider !== 'plex');
	const tooBig = $derived(!!file && file.size > sources.max_upload);

	function pick(k: ImportKind) {
		kind = k;
		error = null;
		file = null;
	}

	async function start() {
		if (!source) return;
		error = null;
		busy = true;
		try {
			if (source.upload) {
				if (!file) return;
				ctrl = new AbortController();
				uploadPct = 0;
				const imp = await uploadFile(source.kind, file, (p) => (uploadPct = p), ctrl.signal);
				oncreated(imp);
			} else {
				if (!serverId) return;
				const sinceMs = since ? new Date(`${since}T00:00:00`).getTime() : 0;
				const imp = await api.post<Import>('/api/v1/imports/pull', {
					server_id: serverId,
					time_zone: pullNeedsZone ? timeZone : '',
					since: sinceMs
				});
				oncreated(imp);
			}
		} catch (err) {
			if (!(err instanceof DOMException && err.name === 'AbortError')) error = errorText(err);
		} finally {
			busy = false;
			uploadPct = null;
			ctrl = null;
		}
	}
</script>

<section class="card card-pad" aria-labelledby="imp-src-h">
	<h2 id="imp-src-h" class="text-base font-semibold text-fg">1. Choose a source</h2>
	<p class="mt-0.5 text-sm text-muted">
		Imported plays are marked as imported and keep a record of where they came from. Values a source did not record stay
		unknown. Nothing is written to your history until you confirm the import.
	</p>

	<fieldset class="mt-4 grid gap-2 md:grid-cols-2">
		<legend class="sr-only">Source</legend>
		{#each sources.sources as s (s.kind)}
			<label class="flex cursor-pointer gap-3 rounded-md border p-3 text-sm {kind === s.kind ? 'border-accent bg-accent-soft' : 'border-line hover:bg-hover'}">
				<input type="radio" name="imp-kind" class="mt-1" value={s.kind} checked={kind === s.kind} onchange={() => pick(s.kind)} />
				<ServiceLogo kind={s.kind} size={24} />
				<span class="min-w-0">
					<span class="block font-medium text-fg">{s.name}</span>
					<span class="mt-0.5 block text-muted">{s.description}</span>
					<span class="mt-1 block text-xs text-subtle">{s.verification}</span>
				</span>
			</label>
		{/each}
	</fieldset>

	<details class="mt-3 text-sm">
		<summary class="cursor-pointer text-muted hover:text-fg">Sources that cannot be imported</summary>
		<ul class="mt-2 space-y-1.5">
			{#each sources.not_supported as u (u.name)}
				<li><span class="font-medium text-fg">{u.name}:</span> <span class="text-muted">{u.reason}</span></li>
			{/each}
		</ul>
	</details>

	{#if source}
		<div class="mt-5 border-t border-line pt-4">
			<p class="text-sm text-muted"><span class="font-medium text-fg">Recorded by this source:</span> {source.records}</p>

			{#if source.upload}
				<div class="mt-3 max-w-xl">
					<label class="label" for="imp-file">File</label>
					<input
						id="imp-file"
						class="input"
						type="file"
						accept={source.extensions?.join(',')}
						onchange={(e) => (file = e.currentTarget.files?.[0] ?? null)}
						aria-describedby="imp-file-help"
						aria-invalid={tooBig ? 'true' : undefined}
					/>
					<p id="imp-file-help" class="mt-1 text-xs text-subtle">
						Up to {formatBytes(sources.max_upload)}. The file is kept on the Waywatch server until the import is committed or
						discarded (at most 24 hours).
					</p>
					{#if tooBig}<p class="mt-1 text-xs text-bad">This file is larger than the upload limit.</p>{/if}
				</div>
			{:else}
				{#if sources.servers.length === 0}
					<Notice kind="info" class="mt-3" title="No servers">Add a server first; history is read through its stored connection.</Notice>
				{:else}
					<div class="mt-3 grid max-w-3xl gap-3 sm:grid-cols-2">
						<div class="sm:col-span-2">
							<label class="label" for="imp-server">Server</label>
							<select id="imp-server" class="select" value={serverId ?? ''} onchange={(e) => (serverId = Number(e.currentTarget.value) || null)}>
								<option value="">Choose…</option>
								{#each sources.servers as s (s.id)}
									<option value={s.id} disabled={!s.available}>
										{s.name} ({providerLabel(s.provider)}){s.available ? '' : ' — not available'}
									</option>
								{/each}
							</select>
							{#each sources.servers.filter((s) => !s.available) as s (s.id)}
								<p class="mt-1 text-xs text-subtle">
									{s.name}: {s.status.support === 'plugin_missing' ? 'the Playback Reporting plugin is not installed.' : s.status.support === 'unknown' ? 'not checked yet; test the server connection first.' : 'cannot provide play history.'}
									{s.status.note ?? ''}
								</p>
							{/each}
						</div>
						{#if pullNeedsZone}
							<div>
								<TimeZoneSelect id="imp-tz" bind:value={timeZone} />
							</div>
						{/if}
						<div>
							<label class="label" for="imp-since">Only plays since (optional)</label>
							<input id="imp-since" class="input" type="date" bind:value={since} />
						</div>
					</div>
				{/if}
			{/if}

			{#if error}<Notice kind="bad" class="mt-3" title={error.message} hint={error.hint} />{/if}

			<div class="mt-4 flex flex-wrap items-center gap-2">
				<button
					type="button"
					class="btn btn-primary"
					disabled={busy || (source.upload ? !file || tooBig : !serverId)}
					onclick={start}
				>
					<Icon name={source.upload ? 'download' : 'refresh'} size={14} class={source.upload ? 'rotate-180' : ''} />
					{#if busy}
						{source.upload ? `Uploading${uploadPct !== null ? ` ${uploadPct}%` : '…'}` : 'Reading history…'}
					{:else}
						{source.upload ? 'Upload and continue' : 'Read history'}
					{/if}
				</button>
				{#if busy && source.upload}
					<button type="button" class="btn btn-ghost" onclick={() => ctrl?.abort()}>Cancel upload</button>
				{/if}
			</div>
			{#if busy && uploadPct !== null}
				<progress class="mt-2 h-1.5 w-full max-w-xl" max="100" value={uploadPct} aria-label="Upload progress"></progress>
			{/if}
		</div>
	{/if}
</section>
