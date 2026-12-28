<script lang="ts">
	// The badge pack shown on streams, plays and library items, for everyone.
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { forgetBadges, type PackBadge as Badge } from '../../badges.svelte.ts';
	import { formatDateTime, plural } from '../../format.ts';
	import { toast } from '../../toast.svelte.ts';
	import ErrorState from '../ErrorState.svelte';
	import PackBadge from '../PackBadge.svelte';
	import Section from './Section.svelte';

	interface Settings {
		url: string;
		loaded_at: number | null;
		skipped: number;
		items: Badge[];
	}
	const SHOWN = 60;

	let current = $state<Settings | null>(null);
	let url = $state('');
	let loadError = $state<unknown>(null);
	let error = $state('');
	let busy = $state(false);

	async function load() {
		loadError = null;
		try {
			current = await api.get<Settings>('/api/v1/badges/settings');
			url = current.url;
		} catch (err) {
			loadError = err;
		}
	}
	onMount(() => void load());

	async function save(next: string) {
		busy = true;
		error = '';
		try {
			const r = await api.put<Settings>('/api/v1/badges/settings', { url: next });
			current = r;
			url = r.url;
			forgetBadges();
			toast(r.url ? `Loaded ${plural(r.items.length, 'badge')}.` : 'Badge pack removed.');
		} catch (err) {
			error = errorText(err).message;
		} finally {
			busy = false;
		}
	}
	function submit(e: SubmitEvent) {
		e.preventDefault();
		void save(url);
	}
	const same = $derived(url.trim() === (current?.url ?? ''));
</script>

<Section title="Quality badges" description="Badges such as 4K, Dolby Vision and Atmos on streams, plays and library items. Applies to everyone.">
	{#if loadError}
		<ErrorState error={loadError} what="the badge pack" onretry={load} />
	{:else if !current}
		<div class="skeleton h-24"></div>
	{:else}
		<form onsubmit={submit} novalidate>
			<label class="label" for="badge-pack">Badge pack address</label>
			<div class="flex flex-wrap gap-2">
				<input
					id="badge-pack"
					class="input min-w-0 flex-1 basis-72"
					type="url"
					autocomplete="off"
					placeholder="https://example.com/badges.json"
					maxlength="1000"
					bind:value={url}
					aria-invalid={error ? 'true' : undefined}
					aria-describedby="badge-pack-h"
				/>
				<button type="submit" class="btn" disabled={busy || (same && !current.url)}>{busy ? 'Loading…' : same && current.url ? 'Reload' : 'Save'}</button>
				{#if current.url}<button type="button" class="btn btn-ghost" disabled={busy} onclick={() => save('')}>Remove</button>{/if}
			</div>
			<p id="badge-pack-h" class="mt-1 max-w-prose text-xs {error ? 'text-bad' : 'text-muted'}" aria-live="polite">
				{#if error}
					{error}
				{:else}
					Paste the address of a badge pack in the Nuvio format. You can find packs at
					<a class="link" href="https://nuviobadges.com/" target="_blank" rel="noopener noreferrer">nuviobadges.com</a>. Waywatch downloads
					the pack and its images from their host and serves them itself, so viewers’ browsers never contact that host.
				{/if}
			</p>
		</form>
		{#if current.url}
			<div class="mt-5 border-t border-line pt-4">
				<p class="text-xs text-muted">
					{plural(current.items.length, 'badge')}, loaded {formatDateTime(current.loaded_at)}.
					{#if current.skipped}{plural(current.skipped, 'badge')} skipped because Waywatch cannot read the pattern.{/if}
				</p>
				<ul class="mt-3 flex flex-wrap gap-1.5" aria-label="Badges in this pack">
					{#each current.items.slice(0, SHOWN) as b, i (`${b.image ?? ''}${i}`)}<li class="flex"><PackBadge badge={b} /></li>{/each}
				</ul>
				{#if current.items.length > SHOWN}<p class="mt-2 text-xs text-subtle">and {current.items.length - SHOWN} more</p>{/if}
			</div>
		{/if}
	{/if}
</Section>
