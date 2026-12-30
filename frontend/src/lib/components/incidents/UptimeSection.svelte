<script lang="ts">
	import { onMount } from 'svelte';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { formatDuration, humanize, relativeTime } from '../../format.ts';
	import { formatUptime, INCIDENT_SEVERITY, TONE_TEXT, uptimeTone } from '../../ops.ts';
	import type { UptimeResponse } from '../../ops-types.ts';
	import Empty from '../Empty.svelte';
	import ErrorState from '../ErrorState.svelte';
	import UptimeBars from './UptimeBars.svelte';

	let { onincident }: { onincident: (id: number) => void } = $props();

	const data = new Async<UptimeResponse>();
	function load() {
		void data.run((signal) => api.get<UptimeResponse>('/api/v1/uptime', { signal, query: { days: 90 } }), { keep: true });
	}
	onMount(load);
	const WINDOWS = ['24h', '7d', '30d', '90d'];
</script>

<div class="space-y-gutter">
	{#if data.data}
		<p class="text-sm text-muted">
			{data.data.definition} Observed from the {data.data.observed_from}; a server can be reachable from here and not from your viewers, or the other way round.
		</p>
	{/if}

	{#if data.error}
		<ErrorState error={data.error} what="uptime" onretry={load} />
	{:else if data.loading && !data.data}
		<div class="space-y-2"><div class="skeleton h-28"></div><div class="skeleton h-28"></div></div>
	{:else if (data.data?.servers ?? []).length === 0}
		<Empty icon="servers" title="No servers">Add a media server to start measuring availability.</Empty>
	{:else}
		{#each data.data?.servers ?? [] as s (s.server_id)}
			<section class="card card-pad space-y-3" aria-label={s.name}>
				<div class="flex flex-wrap items-center gap-2">
					<h2 class="text-sm font-semibold text-fg">{s.name}</h2>
					<span class="badge text-muted">{s.enabled ? humanize(s.status) || 'Unknown' : 'Monitoring disabled'}</span>
					{#if s.open_incident}
						{@const sev = INCIDENT_SEVERITY[s.open_incident.severity] ?? INCIDENT_SEVERITY.major}
						<button type="button" class="badge {TONE_TEXT[sev.tone]} hover:underline" onclick={() => onincident(s.open_incident!.id)}>
							Open incident: {s.open_incident.title} · {relativeTime(s.open_incident.started_at)}
						</button>
					{/if}
				</div>
				<dl class="grid grid-cols-2 gap-3 sm:grid-cols-4">
					{#each WINDOWS as w (w)}
						{@const span = s.uptime.windows[w]}
						<div>
							<dt class="eyebrow">{w}</dt>
							<dd class="num text-lg font-semibold {TONE_TEXT[uptimeTone(span?.uptime_pct)]}">{formatUptime(span?.uptime_pct)}</dd>
							{#if span}
								<dd class="text-xs text-subtle">
									{#if span.down_ms > 0}down {formatDuration(span.down_ms)}{:else}no downtime{/if}{#if span.maintenance_ms > 0}
										{' '}· maintenance {formatDuration(span.maintenance_ms)}{/if}{#if span.no_data_ms > 0}
										{' '}· no data {formatDuration(span.no_data_ms)}{/if}
								</dd>
							{/if}
						</div>
					{/each}
				</dl>
				<UptimeBars days={s.uptime.days} label="Daily availability of {s.name}" />
			</section>
		{/each}
	{/if}
</div>
