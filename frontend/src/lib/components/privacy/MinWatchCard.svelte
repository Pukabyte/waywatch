<script lang="ts">
	// How long a play must be watched to count.
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, errorText } from '../../api.ts';
	import { session } from '../../session.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import ErrorState from '../ErrorState.svelte';
	import Section from '../settings/Section.svelte';

	const PATH = '/api/v1/history/settings';
	interface HistorySettings {
		min_watch_seconds: number;
	}
	let saved = $state<number | null>(null);
	let value = $state<number | null>(null);
	let loadError = $state<unknown>(null);
	let busy = $state(false);
	const scoped = $derived(session.principal?.server_scope != null);
	const valid = $derived(value !== null && Number.isInteger(value) && value >= 0 && value <= 3600);

	async function load() {
		loadError = null;
		try {
			saved = value = (await api.get<HistorySettings>(PATH)).min_watch_seconds;
		} catch (err) {
			loadError = err;
		}
	}
	onMount(() => void load());

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (!valid) return;
		busy = true;
		try {
			saved = value = (await api.put<HistorySettings>(PATH, { min_watch_seconds: value })).min_watch_seconds;
			toast('Saved. Existing plays are being sorted again; totals update within a few minutes.');
		} catch (err) {
			toast(errorText(err).message, 'bad');
		} finally {
			busy = false;
		}
	}
</script>

<Section title="What counts as a play" description="Keeps quick clicks and scripts that open titles without watching them out of your totals.">
	{#if loadError}
		<ErrorState error={loadError} what="the play setting" onretry={load} />
	{:else if saved === null}
		<div class="skeleton h-10"></div>
	{:else}
		<form class="flex flex-wrap items-end gap-3" onsubmit={save}>
			<div>
				<label class="label" for="min-watch">Minimum watch time (seconds)</label>
				<input id="min-watch" class="input w-40" type="number" min="0" max="3600" step="1" required bind:value disabled={scoped} aria-describedby="min-watch-help" />
			</div>
			<button type="submit" class="btn btn-primary" disabled={scoped || busy || !valid || value === saved}>Save</button>
		</form>
		<p id="min-watch-help" class="mt-3 max-w-prose text-xs text-muted">
			Anything watched for less is kept as a short attempt: it is left out of plays, statistics and reports, but you can still
			<a class="text-accent hover:underline" href={resolve('history') + '?short=1'}>see it in History</a>. Finished plays always count. This also applies to
			plays already recorded, and nothing is deleted. 0 counts everything.
			{#if scoped}Accounts restricted to specific servers cannot change this.{/if}
		</p>
	{/if}
</Section>
