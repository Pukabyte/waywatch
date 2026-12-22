<script lang="ts">
	import { onMount } from 'svelte';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { can } from '../../session.svelte.ts';
	import { directory } from '../../directory.svelte.ts';
	import { formatDateTime, formatNumber, humanize, methodLabel, relativeTime } from '../../format.ts';
	import { CONFIDENCE, FINDING_SEVERITY, RANGES, rangeFor, TONE_TEXT, type RangeKey } from '../../ops.ts';
	import type { Confidence, DiagOverview } from '../../ops-types.ts';
	import Empty from '../Empty.svelte';
	import { TableSort } from '../../sort.svelte.ts';
	import SortHeader from '../SortHeader.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Notice from '../Notice.svelte';
	import StatTile from '../StatTile.svelte';
	import FindingCard from './FindingCard.svelte';

	interface Props {
		onplay: (id: number) => void;
	}
	let { onplay }: Props = $props();

	let range = $state<RangeKey>('7d');
	let serverId = $state<number | null>(null);
	const overview = new Async<DiagOverview>();
	const allowed = can('history.view');

	function load() {
		if (!allowed) return;
		const r = rangeFor(range);
		void overview.run(
			(signal) =>
				api.get<DiagOverview>('/api/v1/diagnostics/overview', {
					signal,
					query: { from: r.from, to: r.to, server_id: serverId }
				}),
			{ keep: true }
		);
	}
	onMount(load);

	const CONF_ORDER: Confidence[] = ['confirmed', 'likely', 'suspected'];
	const sort = new TableSort<DiagOverview['availability'][number]>({
		name: (a) => a.server_name,
		polls: (a) => a.checks,
		failed: (a) => a.failed,
		incidents: (a) => a.incidents,
		interrupted: (a) => a.interrupted_plays
	});
</script>

{#if !allowed}
	<Empty icon="lock" title="No permission">Playback diagnostics read play history, which needs the history.view permission.</Empty>
{:else}
	<div class="space-y-gutter">
		<div class="flex flex-wrap items-end gap-3">
			<div>
				<label class="label" for="diag-range">Range</label>
				<select id="diag-range" class="select w-44" bind:value={range} onchange={load}>
					{#each RANGES as r (r.key)}<option value={r.key}>{r.label}</option>{/each}
				</select>
			</div>
			<div>
				<label class="label" for="diag-server">Server</label>
				<select id="diag-server" class="select w-52" bind:value={serverId} onchange={load}>
					<option value={null}>All servers</option>
					{#each directory.options as o (o.id)}<option value={o.id}>{o.name}</option>{/each}
				</select>
			</div>
			<button type="button" class="btn" onclick={load} disabled={overview.loading}>
				{overview.loading ? 'Analysing…' : 'Refresh'}
			</button>
		</div>

		<details class="card card-pad text-sm">
			<summary class="cursor-pointer font-medium text-fg">How to read the findings</summary>
			<ul class="mt-2 space-y-1.5 text-muted">
				{#each CONF_ORDER as c (c)}
					<li><span class="badge {TONE_TEXT[CONFIDENCE[c].tone]}">{CONFIDENCE[c].label}</span> {CONFIDENCE[c].description}</li>
				{/each}
				<li>
					Waywatch sees what the media server reports and whether the server answered its own polls. It cannot see a viewer's screen or network, so it never confirms buffering and does not blame a client or server without evidence.
				</li>
			</ul>
		</details>

		{#if overview.error}
			<ErrorState error={overview.error} what="playback diagnostics" onretry={load} />
		{:else}
			{@const ov = overview.data}
			<div class="grid grid-cols-2 gap-gutter md:grid-cols-3 xl:grid-cols-6">
				<StatTile label="Plays analysed" value={formatNumber(ov?.summary.plays)} loading={!ov} />
				<StatTile label="Converted" value={formatNumber(ov?.summary.converted)} sub="Direct stream or transcode" loading={!ov} />
				<StatTile label="Suspected stalls" value={formatNumber(ov?.summary.with_suspected_stalls)} sub="Plays with at least one" loading={!ov} />
				<StatTile label="Slow transcodes" value={formatNumber(ov?.summary.slow_transcodes)} sub="Below real time while playing" loading={!ov} />
				<StatTile label="Interrupted" value={formatNumber(ov?.summary.interrupted_by_server)} sub="Server unreachable during play" loading={!ov} />
				<StatTile label="Transcoder sampled" value={formatNumber(ov?.summary.with_transcoder_samples)} sub="Plays with live speed data" loading={!ov} />
			</div>

			{#if ov?.summary.truncated}
				<Notice kind="warn" title="Range truncated">Only the newest 20,000 plays were analysed. Choose a shorter range or one server for a complete picture.</Notice>
			{/if}

			{#if ov}
				<section class="card" aria-labelledby="diag-agg">
					<header class="border-b border-line px-pad py-3">
						<h2 id="diag-agg" class="text-sm font-semibold text-fg">Patterns across plays</h2>
						<p class="text-xs text-muted">Repeated problems grouped by device, client, server or reason.</p>
					</header>
					<div class="card-pad">
						{#if ov.findings.length === 0}
							<Empty icon="check-circle" title="No recurring problems found">
								{ov.summary.plays === 0 ? 'No plays started in this range.' : 'Nothing in this range met the thresholds for a pattern.'}
							</Empty>
						{:else}
							<div class="grid gap-2 xl:grid-cols-2">
								{#each ov.findings as f, i (i)}<FindingCard finding={f} {onplay} />{/each}
							</div>
						{/if}
					</div>
				</section>

				<section class="card" aria-labelledby="diag-avail">
					<header class="border-b border-line px-pad py-3">
						<h2 id="diag-avail" class="text-sm font-semibold text-fg">Server reachability</h2>
						<p class="text-xs text-muted">Waywatch's own polls in this range, observed from the {ov.observed_from}.</p>
					</header>
					{#if ov.availability.length === 0}
						<div class="card-pad"><p class="text-sm text-muted">No polls recorded in this range.</p></div>
					{:else}
						<div class="overflow-x-auto">
							<table class="table">
								<thead>
									<tr>
										<SortHeader key="name" sort={sort.current} onsort={sort.toggle}>Server</SortHeader>
										<SortHeader key="polls" sort={sort.current} onsort={sort.toggle} num>Polls</SortHeader>
										<SortHeader key="failed" sort={sort.current} onsort={sort.toggle} num>Failed</SortHeader>
										<SortHeader key="incidents" sort={sort.current} onsort={sort.toggle} num>Incidents</SortHeader>
										<SortHeader key="interrupted" sort={sort.current} onsort={sort.toggle} num>Plays interrupted</SortHeader>
									</tr>
								</thead>
								<tbody>
									{#each sort.apply(ov.availability) as a (a.server_id)}
										<tr>
											<td>{a.server_name}</td>
											<td class="num text-right">{formatNumber(a.checks)}</td>
											<td class="num text-right {a.failed > 0 ? 'text-warn' : ''}">{formatNumber(a.failed)}</td>
											<td class="num text-right">{formatNumber(a.incidents)}</td>
											<td class="num text-right">{formatNumber(a.interrupted_plays)}</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</div>
					{/if}
				</section>

				<section class="card" aria-labelledby="diag-flagged">
					<header class="border-b border-line px-pad py-3">
						<h2 id="diag-flagged" class="text-sm font-semibold text-fg">Plays with findings</h2>
						<p class="text-xs text-muted">Newest first, at most 200. Select a play for its findings and timeline.</p>
					</header>
					{#if ov.flagged_plays.length === 0}
						<div class="card-pad"><p class="text-sm text-muted">No plays in this range have findings.</p></div>
					{:else}
						<div class="overflow-x-auto">
							<table class="table">
								<thead>
									<tr>
										<th scope="col">Started</th>
										<th scope="col">Title</th>
										<th scope="col">Viewer</th>
										<th scope="col">Method</th>
										<th scope="col">Findings</th>
									</tr>
								</thead>
								<tbody>
									{#each ov.flagged_plays as fp (fp.id)}
										{@const sev = FINDING_SEVERITY[fp.severity] ?? FINDING_SEVERITY.info}
										<tr class="row-link" onclick={() => onplay(fp.id)}>
											<td class="whitespace-nowrap">
												<span class="num">{formatDateTime(fp.started_at)}</span>
												<span class="block text-xs text-subtle">{relativeTime(fp.started_at)}</span>
											</td>
											<td class="max-w-72">
												<button type="button" class="link text-left" onclick={(e) => { e.stopPropagation(); onplay(fp.id); }}>
													{fp.series_title ? `${fp.series_title} · ` : ''}{fp.title}
												</button>
												<span class="block text-xs text-subtle">{fp.server_name}</span>
											</td>
											<td>
												{fp.user_name}
												<span class="block text-xs text-subtle">{fp.client}{fp.device_name ? ` · ${fp.device_name}` : ''}</span>
											</td>
											<td class="whitespace-nowrap">{methodLabel(fp.play_method)}</td>
											<td>
												<span class="badge {TONE_TEXT[sev.tone]}">{sev.label}</span>
												<span class="text-xs text-muted">{fp.codes.map(humanize).join(', ')}</span>
											</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</div>
					{/if}
				</section>
			{/if}
		{/if}
	</div>
{/if}
