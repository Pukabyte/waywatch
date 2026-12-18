<script lang="ts">
	import { onMount } from 'svelte';
	import { api, ApiError, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { chartColors } from '../../charts.ts';
	import {
		cacheVerdict,
		compareRows,
		groupForm,
		groupInput,
		groupProblems,
		move,
		scheduleText,
		TREND_METRICS,
		trendGapMs,
		trendLines,
		type Comparison,
		type ComparisonListItem,
		type Group,
		type GroupForm,
		type GroupsResponse,
		type ProbeOption,
		type TrendMetric,
		type TrendSeries
	} from '../../compare.ts';
	import { directory } from '../../directory.svelte.ts';
	import { formatBytes, formatDateTime, humanize, relativeTime } from '../../format.ts';
	import { formatMbps, formatMs, RANGES, rangeFor, TONE_TEXT, type RangeKey } from '../../ops.ts';
	import type { Endpoint } from '../../ops-types.ts';
	import { toast } from '../../toast.svelte.ts';
	import ChartCard from '../ChartCard.svelte';
	import Dialog from '../Dialog.svelte';
	import Empty from '../Empty.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import { timeLineOption } from '../infra/timeChart.ts';
	import EndpointResultView from './EndpointResultView.svelte';
	import FindingCard from './FindingCard.svelte';

	const groups = new Async<GroupsResponse>();
	const endpoints = new Async<{ endpoints: Endpoint[] }>();

	function load() {
		void groups.run((signal) => api.get<GroupsResponse>('/api/v1/diagnostics/groups', { signal }), { keep: true });
	}
	onMount(() => {
		void endpoints.run((signal) => api.get<{ endpoints: Endpoint[] }>('/api/v1/diagnostics/endpoints', { signal }));
		load();
	});

	const epById = $derived(new Map((endpoints.data?.endpoints ?? []).map((e) => [e.id, e])));
	const epLabel = (id: number) => epById.get(id)?.label ?? `Endpoint #${id}`;
	const limits = $derived(groups.data?.limits ?? null);

	// ---------------------------------------------------------------- selection
	let selectedId = $state<number | null>(null);
	const selected = $derived((groups.data?.groups ?? []).find((g) => g.id === selectedId) ?? null);
	const history = new Async<{ comparisons: ComparisonListItem[] }>();
	const detail = new Async<Comparison>();
	const trend = new Async<{ from: number; to: number; series: TrendSeries[] }>();
	let range = $state<RangeKey>('7d');
	let metric = $state<TrendMetric>('single_mbps');
	let resultOpen = $state(false);
	let resultIdx = $state(0);

	function loadHistory(g: Group) {
		void history.run((signal) => api.get<{ comparisons: ComparisonListItem[] }>(`/api/v1/diagnostics/groups/${g.id}/comparisons`, { signal }));
	}
	function loadTrend(g: Group) {
		const r = rangeFor(range);
		void trend.run((signal) =>
			api.get<{ from: number; to: number; series: TrendSeries[] }>(`/api/v1/diagnostics/groups/${g.id}/trend`, { signal, query: { from: r.from, to: r.to } })
		);
	}
	function showComparison(id: number) {
		void detail.run((signal) => api.get<Comparison>(`/api/v1/diagnostics/comparisons/${id}`, { signal }));
	}
	function select(g: Group, latest?: Comparison) {
		selectedId = g.id;
		if (latest) detail.data = latest;
		else if (g.last_comparison) showComparison(g.last_comparison.id);
		else detail.data = null;
		loadHistory(g);
		loadTrend(g);
	}

	const rows = $derived(detail.data ? compareRows(detail.data) : []);
	const trendOption = $derived.by(() => {
		const d = trend.data;
		if (!d || !selected) return null;
		const lines = trendLines(d.series, metric);
		if (lines.length === 0) return null;
		const unit = TREND_METRICS.find((m) => m.key === metric)?.unit;
		return timeLineOption(chartColors(), lines, {
			format: (v) => (unit === 'mbps' ? formatMbps(v) : formatMs(v)),
			gapMs: trendGapMs(selected.schedule_minutes),
			from: d.from,
			to: d.to
		});
	});
	const trendTable = $derived.by(() => {
		const d = trend.data;
		if (!d) return null;
		const unit = TREND_METRICS.find((m) => m.key === metric)?.unit;
		const rowsOut: (string | number)[][] = [];
		for (const s of d.series)
			for (const p of s.points.slice(-200)) {
				const v = p[metric];
				rowsOut.push([formatDateTime(p.ts), s.label, v === null ? 'Not measured' : unit === 'mbps' ? formatMbps(v) : formatMs(v)]);
			}
		return { columns: ['Time', 'Endpoint', TREND_METRICS.find((m) => m.key === metric)?.label ?? metric], rows: rowsOut };
	});

	// ---------------------------------------------------------------- compare
	let comparing = $state<Record<number, boolean>>({});

	async function compare(g: Group) {
		comparing[g.id] = true;
		try {
			const c = await api.post<Comparison>(`/api/v1/diagnostics/groups/${g.id}/compare`, {});
			const failed = c.endpoints.filter((e) => !e.point.ok).length;
			toast(failed ? `${g.name}: compared, ${failed} endpoint test${failed === 1 ? '' : 's'} failed.` : `${g.name}: comparison finished.`, failed ? 'bad' : 'ok');
			load();
			select(g, c);
		} catch (err) {
			const t = errorText(err);
			const wait = err instanceof ApiError && err.retryAfter ? ` Try again in ${err.retryAfter} s.` : '';
			toast(t.message + wait, 'bad');
		} finally {
			comparing[g.id] = false;
		}
	}

	// ---------------------------------------------------------------- editor
	let editOpen = $state(false);
	let editing = $state<Group | null>(null);
	let form = $state<GroupForm | null>(null);
	let saving = $state(false);
	let saveError = $state<{ message: string; hint: string } | null>(null);
	let showProblems = $state(false);
	const probeOptions = new Async<{ checks: ProbeOption[] }>();

	const candidates = $derived((endpoints.data?.endpoints ?? []).filter((e) => form && e.server_id === form.server_id));
	const problems = $derived(form && limits ? groupProblems(form, limits) : []);

	function loadProbeOptions(serverId: number | null) {
		if (!serverId || !groups.data?.probes_allowed) {
			probeOptions.data = { checks: [] };
			return;
		}
		void probeOptions.run((signal) => api.get<{ checks: ProbeOption[] }>('/api/v1/diagnostics/probe-options', { signal, query: { server_id: serverId } }));
	}

	function openEditor(g: Group | null) {
		if (!limits) return;
		editing = g;
		form = groupForm(limits, g ?? undefined);
		if (!g && directory.options.length === 1) form.server_id = directory.options[0].id;
		saveError = null;
		showProblems = false;
		loadProbeOptions(form.server_id);
		editOpen = true;
	}

	function serverChanged() {
		if (!form) return;
		form.endpoint_ids = [];
		form.probe_check_ids = [];
		loadProbeOptions(form.server_id);
	}

	function toggleMember(id: number, on: boolean) {
		if (!form) return;
		form.endpoint_ids = on ? [...form.endpoint_ids.filter((x) => x !== id), id] : form.endpoint_ids.filter((x) => x !== id);
	}
	function toggleProbe(id: number, on: boolean) {
		if (!form) return;
		form.probe_check_ids = on ? [...form.probe_check_ids.filter((x) => x !== id), id] : form.probe_check_ids.filter((x) => x !== id);
	}

	async function save(ev: SubmitEvent) {
		ev.preventDefault();
		if (!form) return;
		showProblems = true;
		if (problems.length) return;
		saving = true;
		saveError = null;
		try {
			const body = groupInput(form);
			const g = editing
				? await api.patch<Group>(`/api/v1/diagnostics/groups/${editing.id}`, body)
				: await api.post<Group>('/api/v1/diagnostics/groups', body);
			toast(editing ? 'Group saved.' : 'Group added.');
			editOpen = false;
			selectedId = g.id;
			load();
		} catch (err) {
			saveError = errorText(err);
		} finally {
			saving = false;
		}
	}

	// ---------------------------------------------------------------- delete
	let delOpen = $state(false);
	let delTarget = $state<Group | null>(null);
	let delBusy = $state(false);
	let delError = $state<{ message: string; hint: string } | null>(null);

	async function remove() {
		if (!delTarget) return;
		delBusy = true;
		delError = null;
		try {
			await api.del(`/api/v1/diagnostics/groups/${delTarget.id}`, { query: { confirm: 'true' } });
			toast('Group deleted.');
			if (selectedId === delTarget.id) selectedId = null;
			delOpen = false;
			load();
		} catch (err) {
			delError = errorText(err);
		} finally {
			delBusy = false;
		}
	}
</script>

<div class="space-y-gutter">
	<Notice kind="info" title="Observed from the Waywatch host, one endpoint after another">
		A comparison runs the bounded endpoint test against every endpoint of a group, in order, never at the same time, each within its own byte, time and bandwidth limits. The numbers describe the network path from the machine running Waywatch at that moment, not what viewers experience. Caching is only reported when a cache header says so.
	</Notice>

	<div class="flex flex-wrap items-center justify-between gap-2">
		{#if limits}
			<p class="text-xs text-subtle">
				{limits.min_members} to {limits.max_members} endpoints of one server per group, up to {limits.max_groups_per_server} groups per server. Schedules are off by default; when on, every
				{limits.min_schedule_minutes} to {limits.max_schedule_minutes} minutes.
			</p>
		{:else}<span></span>{/if}
		<button
			type="button"
			class="btn btn-primary btn-sm"
			onclick={() => openEditor(null)}
			disabled={!limits || (endpoints.data?.endpoints.length ?? 0) < 2}
			title={(endpoints.data?.endpoints.length ?? 0) < 2 ? 'Add at least two endpoints of one server under Endpoint tests first.' : undefined}
		>
			<Icon name="plus" size={14} /> Add group
		</button>
	</div>

	{#if groups.error}
		<ErrorState error={groups.error} what="endpoint groups" onretry={load} />
	{:else if groups.loading && !groups.data}
		<div class="space-y-2"><div class="skeleton h-16"></div><div class="skeleton h-16"></div></div>
	{:else if (groups.data?.groups ?? []).length === 0}
		<Empty icon="globe" title="No endpoint groups">
			Group the addresses of one server, for example its CDN hostname, its origin and a reverse proxy, to test them side by side. Add the endpoints under Endpoint tests first.
		</Empty>
	{:else}
		<ul class="space-y-2" aria-label="Endpoint groups">
			{#each groups.data?.groups ?? [] as g (g.id)}
				<li class="card flex flex-wrap items-center gap-3 px-pad py-3 {selectedId === g.id ? 'ring-1 ring-accent' : ''}">
					<div class="min-w-0 flex-1">
						<p class="text-sm font-medium text-fg">
							{g.name} <span class="text-xs font-normal text-subtle">· {directory.name(g.server_id)}</span>
						</p>
						<p class="text-xs text-muted">{g.endpoint_ids.map(epLabel).join(' → ')}</p>
						<p class="text-xs text-subtle">
							{scheduleText(g.schedule_minutes)}{g.probe_check_ids.length ? ` · ${g.probe_check_ids.length} probe check${g.probe_check_ids.length === 1 ? '' : 's'}` : ''} ·
							{g.last_comparison ? `last compared ${relativeTime(g.last_comparison.ts)} (${g.last_comparison.source})` : 'not compared yet'}
						</p>
					</div>
					<div class="flex flex-wrap gap-1">
						<button type="button" class="btn btn-sm" onclick={() => compare(g)} disabled={comparing[g.id]} aria-busy={comparing[g.id] || undefined}>
							<Icon name="play" size={14} /> {comparing[g.id] ? 'Comparing…' : 'Compare now'}<span class="sr-only"> {g.name}</span>
						</button>
						<button type="button" class="btn btn-ghost btn-sm" onclick={() => select(g)} aria-pressed={selectedId === g.id}>
							Results<span class="sr-only"> of {g.name}</span>
						</button>
						<button type="button" class="btn btn-ghost btn-sm" onclick={() => openEditor(g)} disabled={!limits}>
							<Icon name="edit" size={14} /> Edit<span class="sr-only"> {g.name}</span>
						</button>
						<button type="button" class="btn btn-ghost btn-sm" onclick={() => { delTarget = g; delError = null; delOpen = true; }}>
							<Icon name="trash" size={14} /> Delete<span class="sr-only"> {g.name}</span>
						</button>
					</div>
					{#if comparing[g.id]}
						<p class="w-full text-xs text-subtle" role="status">Testing {g.endpoint_ids.length} endpoints one after another; this can take a few minutes.</p>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}

	{#if selected}
		<section class="card space-y-4 p-pad" aria-labelledby="cmp-h">
			<header class="flex flex-wrap items-baseline justify-between gap-2">
				<h2 id="cmp-h" class="text-base font-semibold text-fg">{selected.name}</h2>
				{#if detail.data}
					<p class="text-xs text-subtle">
						{formatDateTime(detail.data.ts)} · {detail.data.source} · {(detail.data.duration_ms / 1000).toFixed(1)} s · {formatBytes(detail.data.bytes_total)} downloaded ·
						<span class="font-medium text-muted">observed from the {detail.data.observed_from}</span>
					</p>
				{/if}
			</header>

			{#if detail.error}
				<ErrorState error={detail.error} what="the comparison" compact />
			{:else if detail.loading && !detail.data}
				<div class="skeleton h-40"></div>
			{:else if !detail.data}
				<p class="text-sm text-muted">Not compared yet. Use Compare now to test the endpoints.</p>
			{:else}
				{@const c = detail.data}
				<p class="text-xs text-subtle">{c.note}</p>
				<div class="overflow-x-auto">
					<table class="table">
						<caption class="sr-only">Endpoints of {c.group_name} side by side, in test order</caption>
						<thead>
							<tr>
								<th scope="col">Measurement</th>
								{#each c.endpoints as e (e.endpoint_id)}
									<th scope="col">{e.label} <span class="font-normal text-subtle">· {e.kind === 'cdn' ? 'CDN' : humanize(e.kind)}</span></th>
								{/each}
							</tr>
						</thead>
						<tbody>
							{#each rows as r (r.key)}
								<tr>
									<th scope="row" class="font-normal text-muted">{r.label}</th>
									{#each r.values as v, i (i)}
										<td class="num {r.best === i ? 'font-semibold text-fg' : ''} {r.key === 'ok' && !c.endpoints[i].point.ok ? 'text-bad' : ''}">
											{v}{#if r.best === i}<span class="sr-only"> (best in this comparison)</span>{/if}
											{#if r.key === 'verdict'}
												{@const cv = cacheVerdict(c.endpoints[i].cache_verdict)}
												<span class="block text-xs {TONE_TEXT[cv.tone]}">{cv.description}</span>
											{/if}
											{#if r.key.endsWith('mbps') && c.endpoints[i].point.capped}<span class="block text-xs text-warn">At the bandwidth limit</span>{/if}
										</td>
									{/each}
								</tr>
							{/each}
							<tr>
								<th scope="row" class="font-normal text-muted">Full result</th>
								{#each c.endpoints as e, i (e.endpoint_id)}
									<td>
										<button type="button" class="link text-xs" onclick={() => { resultIdx = i; resultOpen = true; }} disabled={!e.result}>
											Details<span class="sr-only"> of {e.label}</span>
										</button>
									</td>
								{/each}
							</tr>
						</tbody>
					</table>
				</div>
				<p class="text-xs text-subtle">Bold marks the best measured value of a row in this comparison only. One comparison is a snapshot; use the history below before drawing conclusions.</p>

				{#if c.findings.length}
					<section aria-labelledby="cmp-findings" class="space-y-2">
						<h3 id="cmp-findings" class="eyebrow">Findings</h3>
						{#each c.findings as f, i (i)}<FindingCard finding={f} />{/each}
					</section>
				{/if}

				<section aria-labelledby="cmp-regional" class="space-y-2">
					<h3 id="cmp-regional" class="eyebrow">Remote probes</h3>
					{#if c.regional_hidden}
						<p class="text-sm text-muted">Probe results are attached, but seeing them needs the infrastructure.manage permission.</p>
					{:else if c.regional.length === 0}
						<p class="text-sm text-muted">No probe checks attached, or no results from probe agents yet.</p>
					{:else}
						<Notice kind="info">{c.regional_note ?? groups.data?.regional_probe_note}</Notice>
						<div class="overflow-x-auto">
							<table class="table">
								<thead>
									<tr>
										<th scope="col">Probe location</th><th scope="col">Check</th><th scope="col">Status</th>
										<th scope="col" class="text-right">Latency</th><th scope="col" class="text-right">First byte</th><th scope="col" class="text-right">Throughput</th><th scope="col">Result time</th>
									</tr>
								</thead>
								<tbody>
									{#each c.regional as r (`${r.check_id}-${r.agent_id}`)}
										<tr>
											<td>{r.location || 'No location'} <span class="text-xs text-subtle">· {r.agent_name}</span></td>
											<td>{r.check_name} <span class="text-xs text-subtle">· {humanize(r.kind)}</span></td>
											<td class={r.status === 'ok' ? 'text-ok' : r.status === 'down' ? 'text-bad' : 'text-subtle'}>{humanize(r.status)}{r.error ? `: ${r.error}` : ''}</td>
											<td class="num text-right">{formatMs(r.latency_ms)}</td>
											<td class="num text-right">{formatMs(r.ttfb_ms)}</td>
											<td class="num text-right">{formatMbps(r.throughput_mbps)}</td>
											<td class="text-xs text-subtle">{r.ts ? relativeTime(r.ts) : '—'}</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</div>
					{/if}
				</section>
			{/if}

			<section aria-labelledby="cmp-trend" class="space-y-2">
				<div class="flex flex-wrap items-center justify-between gap-2">
					<h3 id="cmp-trend" class="eyebrow">History</h3>
					<div class="flex flex-wrap gap-2">
						<label class="sr-only" for="cmp-metric">Measurement</label>
						<select id="cmp-metric" class="select w-auto" bind:value={metric}>
							{#each TREND_METRICS as m (m.key)}<option value={m.key}>{m.label}</option>{/each}
						</select>
						<label class="sr-only" for="cmp-range">Time range</label>
						<select id="cmp-range" class="select w-auto" bind:value={range} onchange={() => selected && loadTrend(selected)}>
							{#each RANGES as r (r.key)}<option value={r.key}>{r.label}</option>{/each}
						</select>
					</div>
				</div>
				<ChartCard
					title={TREND_METRICS.find((m) => m.key === metric)?.label ?? 'Trend'}
					note="One point per comparison and endpoint, measured from the Waywatch host. Unmeasured values are left out; lines break where comparisons are missing."
					option={trendOption}
					label="{TREND_METRICS.find((m) => m.key === metric)?.label} per endpoint of {selected.name}"
					loading={trend.loading}
					error={trend.error}
					onretry={() => selected && loadTrend(selected)}
					empty={!trendOption}
					emptyText="No measured values in this period."
					table={trendTable}
					height={220}
				/>
				{#if trend.data?.series.some((s) => s.truncated)}<p class="text-xs text-subtle">Only the newest 2000 points per endpoint are shown.</p>{/if}

				<h4 class="eyebrow pt-2">Stored comparisons</h4>
				{#if history.error}
					<ErrorState error={history.error} what="stored comparisons" compact />
				{:else if (history.data?.comparisons ?? []).length === 0}
					<p class="text-sm text-muted">{history.loading ? 'Loading…' : 'None stored.'}</p>
				{:else}
					<ul class="space-y-1">
						{#each history.data?.comparisons ?? [] as h (h.id)}
							<li>
								<button
									type="button"
									class="flex w-full flex-wrap items-center gap-2 rounded-md px-2 py-1 text-left text-sm hover:bg-hover"
									onclick={() => showComparison(h.id)}
									aria-current={detail.data?.id === h.id ? 'true' : undefined}
								>
									<span class="num text-muted">{formatDateTime(h.ts)}</span>
									<span class="text-xs text-subtle">{h.source}</span>
									<span class="ml-auto flex flex-wrap gap-3 text-xs">
										{#each h.points as p (p.endpoint_id)}
											<span class={p.ok ? 'text-subtle' : 'text-bad'}>{epLabel(p.endpoint_id)}: {p.ok ? formatMbps(p.single_mbps) : 'failed'}</span>
										{/each}
									</span>
								</button>
							</li>
						{/each}
					</ul>
				{/if}
			</section>
		</section>
	{/if}
</div>

<Dialog bind:open={editOpen} title={editing ? 'Edit endpoint group' : 'Add endpoint group'} description="Endpoints are tested in this order, one after another." size="lg">
	{#if form && limits}
		<form id="group-form" class="grid gap-3" onsubmit={save} novalidate>
			<div class="grid gap-3 sm:grid-cols-2">
				<div>
					<label class="label" for="grp-server">Server</label>
					<select id="grp-server" class="select" bind:value={form.server_id} onchange={serverChanged} required disabled={Boolean(editing)}>
						<option value={null} disabled>Choose a server</option>
						{#each directory.options as o (o.id)}<option value={o.id}>{o.name}</option>{/each}
					</select>
				</div>
				<div>
					<label class="label" for="grp-name">Name</label>
					<input id="grp-name" class="input" bind:value={form.name} required maxlength="100" placeholder="Public paths" />
				</div>
			</div>

			<fieldset>
				<legend class="label">Endpoints ({limits.min_members} to {limits.max_members})</legend>
				{#if !form.server_id}
					<p class="help">Choose a server first.</p>
				{:else if candidates.length === 0}
					<p class="help">This server has no test endpoints yet. Add them under Endpoint tests.</p>
				{:else}
					<ul class="space-y-1">
						{#each candidates as e (e.id)}
							<li>
								<label class="flex items-center gap-2 text-sm">
									<input type="checkbox" class="checkbox" checked={form.endpoint_ids.includes(e.id)} onchange={(ev) => toggleMember(e.id, ev.currentTarget.checked)} />
									{e.label} <span class="text-xs text-subtle">· {e.kind === 'cdn' ? 'CDN' : humanize(e.kind)}{e.test_path ? '' : ' · no test file'}</span>
								</label>
							</li>
						{/each}
					</ul>
				{/if}
			</fieldset>

			{#if form.endpoint_ids.length > 1}
				<div>
					<p class="label" id="grp-order">Test order</p>
					<ol class="space-y-1" aria-labelledby="grp-order">
						{#each form.endpoint_ids as id, i (id)}
							<li class="flex items-center gap-2 rounded-md border border-line px-2 py-1 text-sm">
								<span class="num w-5 text-subtle">{i + 1}.</span>
								<span class="flex-1">{epLabel(id)}</span>
								<button type="button" class="btn btn-ghost btn-sm" disabled={i === 0} onclick={() => form && (form.endpoint_ids = move(form.endpoint_ids, i, -1))}>
									Up<span class="sr-only"> {epLabel(id)}</span>
								</button>
								<button type="button" class="btn btn-ghost btn-sm" disabled={i === form.endpoint_ids.length - 1} onclick={() => form && (form.endpoint_ids = move(form.endpoint_ids, i, 1))}>
									Down<span class="sr-only"> {epLabel(id)}</span>
								</button>
							</li>
						{/each}
					</ol>
					<p class="help">Give each endpoint its kind (CDN, origin, proxy) under Endpoint tests: CDN endpoints are compared with the first origin endpoint of the group.</p>
				</div>
			{/if}

			{#if groups.data?.probes_allowed}
				<fieldset>
					<legend class="label">Remote probe checks (optional)</legend>
					{#if probeOptions.loading}
						<p class="help">Loading…</p>
					{:else if (probeOptions.data?.checks ?? []).length === 0}
						<p class="help">No probe checks are linked to this server.</p>
					{:else}
						<ul class="space-y-1">
							{#each probeOptions.data?.checks ?? [] as p (p.id)}
								<li>
									<label class="flex items-center gap-2 text-sm">
										<input type="checkbox" class="checkbox" checked={form.probe_check_ids.includes(p.id)} onchange={(ev) => toggleProbe(p.id, ev.currentTarget.checked)} />
										{p.name} <span class="truncate font-mono text-xs text-subtle">· {p.kind} · {p.target}</span>
									</label>
								</li>
							{/each}
						</ul>
					{/if}
					<p class="help">Their latest results are shown with each comparison. They measure the probe agent's network at its location, not a viewer's.</p>
				</fieldset>
			{/if}

			<div class="grid gap-3 sm:grid-cols-2">
				<label class="flex items-center gap-2 text-sm sm:col-span-2">
					<input type="checkbox" class="checkbox" bind:checked={form.scheduled} />
					Compare on a schedule
				</label>
				{#if form.scheduled}
					<div>
						<label class="label" for="grp-schedule">Every (minutes)</label>
						<input id="grp-schedule" class="input num" type="number" min={limits.min_schedule_minutes} max={limits.max_schedule_minutes} step="1" bind:value={form.schedule_minutes} required />
						<p class="help">Each run downloads up to every endpoint's byte limit. Needed for the cdn_degraded notification and rule condition.</p>
					</div>
				{/if}
			</div>

			{#if showProblems && problems.length}
				<Notice kind="bad" title="Check the group">
					<ul class="list-disc pl-4">{#each problems as p (p)}<li>{p}</li>{/each}</ul>
				</Notice>
			{/if}
			{#if saveError}<Notice kind="bad" title={saveError.message} hint={saveError.hint} />{/if}
		</form>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (editOpen = false)}>Cancel</button>
		<button type="submit" form="group-form" class="btn btn-primary" disabled={saving}>{saving ? 'Saving…' : 'Save'}</button>
	{/snippet}
</Dialog>

<Dialog bind:open={resultOpen} title={detail.data?.endpoints[resultIdx] ? `${detail.data.endpoints[resultIdx].label} in this comparison` : 'Result'} variant="drawer">
	{#if detail.data?.endpoints[resultIdx]?.result}
		<EndpointResultView result={detail.data.endpoints[resultIdx].result!} />
	{:else}
		<p class="text-sm text-muted">No result stored.</p>
	{/if}
</Dialog>

<Dialog bind:open={delOpen} title="Delete endpoint group?" size="sm">
	<p class="text-sm text-muted"><span class="font-medium text-fg">{delTarget?.name}</span> and its stored comparisons will be deleted. The endpoints stay.</p>
	{#if delError}<Notice kind="bad" class="mt-3" title={delError.message} hint={delError.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (delOpen = false)}>Cancel</button>
		<button type="button" class="btn btn-danger" onclick={remove} disabled={delBusy} data-autofocus>{delBusy ? 'Deleting…' : 'Delete group'}</button>
	{/snippet}
</Dialog>
