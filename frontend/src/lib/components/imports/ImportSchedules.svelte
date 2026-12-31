<script lang="ts">
	// Automatic imports: which servers Waywatch reads finished plays from by
	// itself, how often, and how the last run went. Changes apply right away.
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { clock } from '../../clock.svelte.ts';
	import { formatDateTime, relativeTime } from '../../format.ts';
	import { browserTimeZone, timeZones, type ImportSchedule, type PullServer } from '../../imports.ts';
	import { toast } from '../../toast.svelte.ts';
	import ErrorState from '../ErrorState.svelte';
	import ServiceLogo from '../ServiceLogo.svelte';

	let { servers }: { servers: PullServer[] } = $props();

	// The providers whose history can be matched exactly (SetHistorySchedule).
	const eligible = $derived(servers.filter((s) => ['emby', 'plex', 'silo'].includes(s.provider)));
	const list = new Async<ImportSchedule[]>();
	const load = () => void list.run((signal) => api.get<{ items: ImportSchedule[] }>('/api/v1/imports/schedules', { signal }).then((r) => r.items), { keep: true });
	$effect(load);

	const EVERY = [
		[300, 'Every 5 minutes'],
		[900, 'Every 15 minutes'],
		[1800, 'Every 30 minutes'],
		[3600, 'Every hour'],
		[21_600, 'Every 6 hours'],
		[43_200, 'Every 12 hours'],
		[86_400, 'Once a day']
	] as const;
	const zones = timeZones();
	let saving = $state<number | null>(null);

	async function save(s: PullServer, change: Partial<ImportSchedule>) {
		saving = s.id;
		try {
			await api.patch(`/api/v1/imports/schedules/${s.id}`, change);
			if (change.enabled !== undefined) toast(change.enabled ? `Automatic imports from ${s.name} are on. The first run starts within a minute or two.` : `Automatic imports from ${s.name} are off.`);
		} catch (err) {
			toast(errorText(err).message, 'bad');
		} finally {
			saving = null;
			load();
		}
	}
</script>

{#if eligible.length}
	<section class="card mt-gutter" aria-labelledby="imp-auto-h">
		<header class="px-pad pt-4 pb-3">
			<h2 id="imp-auto-h" class="text-[0.9375rem] font-semibold tracking-tight text-fg">Automatic imports</h2>
			<p class="mt-0.5 max-w-3xl text-sm text-muted">
				Waywatch reads the last seven days of a server again and again and adds the plays it missed, for example while it was
				not running. For older history, start a new import.
			</p>
		</header>
		{#if list.error}
			<div class="p-pad"><ErrorState error={list.error} what="automatic imports" onretry={load} /></div>
		{:else if !list.data}
			<div class="space-y-2 p-pad" role="status" aria-label="Loading automatic imports"><div class="skeleton h-12"></div></div>
		{:else}
			<ul class="divide-y divide-line/60 border-t border-line">
				{#each eligible as s (s.id)}
					{@const x = list.data.find((i) => i.server_id === s.id)}
					{@const on = x?.enabled ?? false}
					<li class="flex flex-wrap items-center gap-x-5 gap-y-3 px-pad py-3" aria-label={s.name}>
						<label class="flex min-w-0 grow basis-56 items-center gap-3 text-sm">
							<input
								type="checkbox"
								class="checkbox"
								checked={on}
								disabled={saving === s.id || (!on && !s.available)}
								onchange={() => save(s, on ? { enabled: false } : { enabled: true, ...(s.provider === 'emby' && !x ? { time_zone: browserTimeZone() } : {}) })}
							/>
							<ServiceLogo kind={s.provider} size={20} />
							<span class="min-w-0">
								<span class="block truncate font-medium text-fg">{s.name}</span>
								<span class="block text-xs text-muted">
									{#if !s.available}
										{s.status.support === 'plugin_missing' ? 'Needs the Playback Reporting plugin.' : s.status.support === 'unknown' ? 'Not checked yet; test the server connection first.' : 'Cannot provide play history.'}
									{:else if !on}
										Off
									{:else if x?.last_error}
										<span class="text-bad">Last run failed{x.last_started_at ? ` ${relativeTime(x.last_started_at, clock.now)}` : ''}: {x.last_error}</span>
									{:else if x?.last_success_at}
										<span title={formatDateTime(x.last_success_at)}>Last run {relativeTime(x.last_success_at, clock.now)}</span>
									{:else}
										Waiting for the first run
									{/if}
								</span>
							</span>
						</label>
						{#if on && x}
							{#if s.provider === 'emby'}
								<label class="text-xs text-muted">
									Time zone of the server
									<input class="input mt-1 w-52" list="imp-auto-zones" value={x.time_zone} autocomplete="off" spellcheck="false" disabled={saving === s.id} onchange={(e) => save(s, { time_zone: e.currentTarget.value.trim() })} />
								</label>
							{/if}
							<label class="text-xs text-muted">
								How often
								<select class="select mt-1" value={x.interval_seconds} disabled={saving === s.id} onchange={(e) => save(s, { interval_seconds: Number(e.currentTarget.value) })}>
									{#if !EVERY.some(([n]) => n === x.interval_seconds)}<option value={x.interval_seconds}>Every {x.interval_seconds} seconds</option>{/if}
									{#each EVERY as [n, label] (n)}<option value={n}>{label}</option>{/each}
								</select>
							</label>
						{/if}
					</li>
				{/each}
			</ul>
			<datalist id="imp-auto-zones">{#each zones as z (z)}<option value={z}></option>{/each}</datalist>
		{/if}
	</section>
{/if}
