<script lang="ts">
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import { formatDbSize, type GeoSettingsResponse } from '../../geo.ts';
	import { formatDate } from '../../format.ts';
	import ErrorState from '../ErrorState.svelte';
	import Notice from '../Notice.svelte';
	import Section from '../settings/Section.svelte';

	const res = new Async<GeoSettingsResponse>();
	let path = $state('');
	let saving = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);

	function load() {
		void res.run(async (signal) => {
			const r = await api.get<GeoSettingsResponse>('/api/v1/geo/settings', { signal });
			path = r.settings.database_path;
			return r;
		});
	}
	onMount(load);

	const dirty = $derived(!!res.data && path.trim() !== res.data.settings.database_path);
	const st = $derived(res.data?.status);

	async function save() {
		saving = true;
		error = null;
		try {
			const out = await api.patch<GeoSettingsResponse>('/api/v1/geo/settings', { database_path: path.trim() });
			res.data = out;
			path = out.settings.database_path;
			toast(out.status.enabled ? 'Geolocation database loaded.' : 'Geolocation turned off.');
		} catch (err) {
			error = errorText(err);
		} finally {
			saving = false;
		}
	}
</script>

<Section
	title="Geolocation (optional)"
	description="Show where plays came from using a database file on this machine. Off unless you set a file."
>
	{#if res.error && !res.data}
		<ErrorState error={res.error} what="geolocation settings" onretry={load} />
	{:else if !res.data}
		<div class="skeleton h-16" role="status" aria-label="Loading geolocation settings"></div>
	{:else}
		<form
			class="space-y-4"
			onsubmit={(e) => {
				e.preventDefault();
				void save();
			}}
		>
			<div>
				<label class="label" for="ww-geo-path">Path of the .mmdb database</label>
				<input
					id="ww-geo-path"
					class="input font-mono"
					bind:value={path}
					placeholder="/data/GeoLite2-City.mmdb"
					autocomplete="off"
					spellcheck="false"
				/>
				<p class="help">
					Absolute path of a MaxMind-format database readable by Waywatch, for example GeoLite2-City, GeoLite2-Country or
					DB-IP Lite (both free; see the privacy documentation). Leave empty to turn geolocation off. Waywatch reads the
					file locally: no lookups, uploads or downloads, and no coordinates are stored.
				</p>
			</div>

			{#if st?.enabled}
				<Notice kind="ok" title="Database loaded">
					{st.database_type}{st.build_time ? `, built ${formatDate(st.build_time)}` : ''}{st.size_bytes
						? `, ${formatDbSize(st.size_bytes)}`
						: ''}.
					{st.has_cities ? 'Includes cities.' : 'Country level only: the Locations card shows countries.'}
				</Notice>
			{:else if st?.configured}
				<Notice kind="bad" title="The database could not be loaded">{st.error}</Notice>
			{/if}

			{#if error}<Notice kind="bad" title={error.message} hint={error.hint} />{/if}

			<div class="flex justify-end gap-2">
				<button
					type="button"
					class="btn btn-ghost"
					disabled={!dirty || saving}
					onclick={() => res.data && (path = res.data.settings.database_path)}>Discard</button
				>
				<button type="submit" class="btn btn-primary" disabled={!dirty || saving}>{saving ? 'Saving…' : 'Save'}</button>
			</div>
		</form>
	{/if}
</Section>
