<script lang="ts">
	import { onMount } from 'svelte';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { chartColors } from '../../charts.ts';
	import { formatDateTime } from '../../format.ts';
	import { describeResult, formatMetric, type ProbeResultRow, type ProbeView } from '../../infra.ts';
	import ChartCard from '../ChartCard.svelte';
	import Empty from '../Empty.svelte';
	import ErrorState from '../ErrorState.svelte';
	import StatusChip from './StatusChip.svelte';
	import { timeLineOption } from './timeChart.ts';

	let { check }: { check: ProbeView } = $props();

	const HOURS = [1, 6, 24, 168] as const;
	let hours = $state<(typeof HOURS)[number]>(24);
	const results = new Async<{ rows: ProbeResultRow[]; from: number; to: number }>();

	function load() {
		const to = Date.now();
		const from = to - hours * 3600_000;
		void results.run((signal) =>
			api
				.get<{ results: ProbeResultRow[] }>(`/api/v1/probes/${check.id}/results`, { signal, query: { from, to, limit: 5000 } })
				.then((r) => ({ rows: r.results ?? [], from, to }))
		);
	}

	onMount(load);

	// The metric worth charting per kind.
	const valueOf = (r: ProbeResultRow): number | null =>
		check.kind === 'throughput'
			? (r.detail?.throughput_bps ?? null)
			: check.kind === 'tls'
				? (r.detail?.cert_days_left ?? null)
				: r.latency_ms;
	const fmt = $derived(
		check.kind === 'throughput'
			? (v: number) => formatMetric(v / 8, 'bytes_per_second')
			: check.kind === 'tls'
				? (v: number) => `${Math.floor(v)} d`
				: (v: number) => formatMetric(v, 'ms')
	);
	const what = $derived(check.kind === 'throughput' ? 'Throughput' : check.kind === 'tls' ? 'Certificate days left' : 'Latency');

	const option = $derived.by(() => {
		const d = results.data;
		if (!d || d.rows.length === 0) return null;
		const byLoc: Record<string, [number, number][]> = {};
		for (const r of [...d.rows].reverse()) {
			const v = valueOf(r);
			if (!r.ok || v === null) continue;
			const key = r.location || r.agent_name;
			(byLoc[key] ??= []).push([r.ts, v]);
		}
		const lines = Object.entries(byLoc)
			.sort(([a], [b]) => a.localeCompare(b))
			.map(([name, data]) => ({ name, data }));
		if (lines.length === 0) return null;
		return timeLineOption(chartColors(), lines, { format: fmt, gapMs: check.interval_seconds * 2500, from: d.from, to: d.to });
	});

	const failures = $derived((results.data?.rows ?? []).filter((r) => !r.ok).length);
</script>

<div class="space-y-4">
	<section aria-labelledby="regions-h">
		<h3 id="regions-h" class="eyebrow mb-2">Now, by location</h3>
		{#if !check.regions?.length}
			<p class="text-sm text-muted">No probe agent is assigned to this check yet.</p>
		{:else}
			<ul class="space-y-2">
				{#each check.regions as reg (reg.location)}
					<li class="rounded-md border border-line p-3">
						<div class="flex items-center gap-2">
							<span class="font-medium">{reg.location || 'No location'}</span>
							<StatusChip status={reg.status} />
						</div>
						<ul class="mt-1.5 space-y-1 text-sm">
							{#each reg.agents as ar (ar.agent_id)}
								<li class="flex flex-wrap items-baseline gap-x-2">
									<span class="text-muted">{ar.agent_name}</span>
									<StatusChip status={ar.status} />
									{#if ar.latency_ms !== null}<span class="num">{formatMetric(ar.latency_ms, 'ms')}</span>{/if}
									<span class="text-xs text-subtle">{describeResult(check.kind, ar.detail)}</span>
									{#if ar.error}<span class="text-xs text-bad">{ar.error}</span>{/if}
								</li>
							{/each}
						</ul>
					</li>
				{/each}
			</ul>
		{/if}
	</section>

	<div class="flex flex-wrap items-center gap-1 rounded-md border border-line bg-surface p-0.5" role="group" aria-label="Time range">
		{#each HOURS as h (h)}
			<button
				type="button"
				class="btn btn-sm border-transparent {hours === h ? 'bg-accent-soft text-fg' : 'btn-ghost'}"
				aria-pressed={hours === h}
				onclick={() => {
					hours = h;
					load();
				}}>{h === 168 ? '7 days' : `${h} h`}</button
			>
		{/each}
	</div>

	<ChartCard
		title="{what} by location"
		note="Successful runs only; failed runs are listed below. Lines break where no result arrived."
		{option}
		label="{what} of {check.name} per location"
		loading={results.loading}
		error={results.error}
		onretry={load}
		empty={!option}
		emptyText="No successful results in this period."
		height={220}
	/>

	<section aria-labelledby="recent-h">
		<h3 id="recent-h" class="eyebrow mb-2">
			Recent results{#if results.data}<span class="font-normal normal-case">{' · '}{failures} failed of {results.data.rows.length}</span>{/if}
		</h3>
		{#if results.error}
			<ErrorState error={results.error} what="results" compact />
		{:else if results.data && results.data.rows.length === 0}
			<Empty icon="signal" title="No results in this period" />
		{:else if results.data}
			<div class="overflow-x-auto">
				<table class="table">
					<thead>
						<tr><th scope="col">Time</th><th scope="col">Location</th><th scope="col">Result</th><th scope="col" class="text-right">Latency</th><th scope="col">Detail</th></tr>
					</thead>
					<tbody>
						{#each results.data.rows.slice(0, 100) as r (r.id)}
							<tr>
								<td class="num whitespace-nowrap text-muted">{formatDateTime(r.ts)}</td>
								<td class="whitespace-nowrap">{r.location || '—'} <span class="text-xs text-subtle">{r.agent_name}</span></td>
								<td><StatusChip status={r.ok ? 'ok' : 'down'} /></td>
								<td class="num text-right">{formatMetric(r.latency_ms, 'ms')}</td>
								<td class="text-xs {r.ok ? 'text-muted' : 'text-bad'}">{r.ok ? describeResult(check.kind, r.detail) : r.error}</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</section>
</div>
