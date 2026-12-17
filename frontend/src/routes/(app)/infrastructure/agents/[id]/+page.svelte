<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, ApiError, errorText } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { chartColors } from '#lib/charts.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { can } from '#lib/session.svelte.ts';
	import { toast } from '#lib/toast.svelte.ts';
	import { formatDateTime, relativeTime } from '#lib/format.ts';
	import {
		capabilityLabel,
		formatMetric,
		pointSpacingMs,
		ROLE_LABELS,
		seriesFor,
		summarize,
		type AgentDetail,
		type AgentRole,
		type MetricUnit,
		type SeriesResult
	} from '#lib/infra.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import StatTile from '#lib/components/StatTile.svelte';
	import ChartCard from '#lib/components/ChartCard.svelte';
	import Dialog from '#lib/components/Dialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import StatusChip from '#lib/components/infra/StatusChip.svelte';
	import { timeLineOption, type TimeLine } from '#lib/components/infra/timeChart.ts';

	const id = $derived(page.params.id ?? '');
	const detail = new Async<AgentDetail>();
	const metrics = new Async<SeriesResult>();

	const RANGES = [
		{ id: '1h', label: '1 h', ms: 3600_000 },
		{ id: '6h', label: '6 h', ms: 6 * 3600_000 },
		{ id: '24h', label: '24 h', ms: 24 * 3600_000 },
		{ id: '7d', label: '7 days', ms: 7 * 86400_000 },
		{ id: '30d', label: '30 days', ms: 30 * 86400_000 }
	] as const;
	let range = $state<(typeof RANGES)[number]>(RANGES[1]);

	function loadDetail(keep = false) {
		void detail.run((signal) => api.get<AgentDetail>(`/api/v1/agents/${encodeURIComponent(id)}`, { signal }), { keep });
	}
	function loadMetrics(keep = false) {
		const to = Date.now();
		const from = to - range.ms;
		void metrics.run(
			(signal) => api.get<SeriesResult>(`/api/v1/agents/${encodeURIComponent(id)}/metrics`, { signal, query: { from, to } }),
			{ keep }
		);
	}

	$effect(() => {
		void id;
		untrack(() => {
			loadDetail();
			loadMetrics();
		});
		const t = setInterval(() => {
			if (document.visibilityState !== 'visible') return;
			untrack(() => {
				loadDetail(true);
				loadMetrics(true);
			});
		}, 60_000);
		return () => clearInterval(t);
	});

	const notFound = $derived(detail.error instanceof ApiError && detail.error.status === 404);
	const a = $derived(detail.data?.agent);
	const s = $derived(summarize(detail.data?.latest));
	const fresh = $derived(a?.status === 'online');
	const caps = $derived([...(a?.capabilities ?? [])].sort((x, y) => Number(y.supported) - Number(x.supported)));

	// ------------------------------------------------ charts
	interface ChartDef {
		title: string;
		unit: MetricUnit;
		max?: number;
		note?: string;
		/** metric and the suffix appended to its label in the legend */
		parts: { metric: string; name: string }[];
		/** Keep only the N series with the highest latest value. */
		top?: number;
	}
	const CHARTS: ChartDef[] = [
		{ title: 'CPU', unit: 'percent', max: 100, parts: [{ metric: 'cpu.percent', name: 'Busy' }, { metric: 'cpu.iowait_percent', name: 'I/O wait' }] },
		{ title: 'Memory', unit: 'percent', max: 100, parts: [{ metric: 'mem.percent', name: 'Memory' }, { metric: 'swap.percent', name: 'Swap' }] },
		{ title: 'Load average', unit: 'load', parts: [{ metric: 'load.1', name: '1 min' }, { metric: 'load.5', name: '5 min' }, { metric: 'load.15', name: '15 min' }] },
		{ title: 'Transcodes', unit: 'count', note: 'Running ffmpeg processes on the host.', parts: [{ metric: 'proc.transcodes', name: 'ffmpeg' }] },
		{ title: 'GPU utilization', unit: 'percent', max: 100, parts: [{ metric: 'gpu.util_percent', name: '' }] },
		{ title: 'Video encoder and decoder', unit: 'percent', max: 100, parts: [{ metric: 'gpu.encoder_percent', name: 'encode' }, { metric: 'gpu.decoder_percent', name: 'decode' }] },
		{ title: 'GPU engines', unit: 'percent', max: 100, top: 8, note: 'Busy time per engine, summed over processes.', parts: [{ metric: 'gpu.engine_percent', name: '' }] },
		{ title: 'GPU memory', unit: 'bytes', parts: [{ metric: 'gpu.mem_used_bytes', name: '' }] },
		{ title: 'Disk usage', unit: 'percent', max: 100, parts: [{ metric: 'disk.percent', name: '' }] },
		{ title: 'Disk throughput', unit: 'bytes_per_second', top: 8, parts: [{ metric: 'diskio.read_bytes_per_sec', name: 'read' }, { metric: 'diskio.write_bytes_per_sec', name: 'write' }] },
		{ title: 'Disk latency', unit: 'ms', top: 8, note: 'Average time per completed request.', parts: [{ metric: 'diskio.read_latency_ms', name: 'read' }, { metric: 'diskio.write_latency_ms', name: 'write' }] },
		{ title: 'Network', unit: 'bytes_per_second', top: 8, parts: [{ metric: 'net.rx_bytes_per_sec', name: 'in' }, { metric: 'net.tx_bytes_per_sec', name: 'out' }] },
		{ title: 'Network errors', unit: 'count', top: 8, parts: [{ metric: 'net.rx_errors', name: 'in' }, { metric: 'net.tx_errors', name: 'out' }] },
		{ title: 'Temperatures', unit: 'celsius', top: 8, parts: [{ metric: 'temp.celsius', name: '' }, { metric: 'gpu.temp_celsius', name: 'GPU' }] },
		{ title: 'Container CPU', unit: 'percent', top: 8, note: '100% is one full core.', parts: [{ metric: 'container.cpu_percent', name: '' }] },
		{ title: 'Container memory', unit: 'bytes', top: 8, parts: [{ metric: 'container.mem_bytes', name: '' }] }
	];

	const charts = $derived.by(() => {
		const res = metrics.data;
		if (!res || !a) return [];
		const c = chartColors();
		const gap = pointSpacingMs(res, a.interval_seconds) * 2.5;
		const out: { def: ChartDef; option: ReturnType<typeof timeLineOption>; table: { columns: string[]; rows: (string | number)[][] } }[] = [];
		for (const def of CHARTS) {
			let lines: (TimeLine & { last: number })[] = [];
			for (const p of def.parts) {
				for (const sr of seriesFor(res, p.metric)) {
					if (sr.data.length === 0) continue;
					const name = [sr.label, p.name].filter(Boolean).join(' ') || def.title;
					lines.push({ name, data: sr.data, last: sr.data[sr.data.length - 1][1] });
				}
			}
			if (lines.length === 0) continue;
			if (def.top && lines.length > def.top) lines = [...lines].sort((x, y) => y.last - x.last).slice(0, def.top);
			const fmt = (v: number) => formatMetric(v, def.unit);
			out.push({
				def,
				option: timeLineOption(c, lines, { format: fmt, gapMs: gap, from: res.from, to: res.to, max: def.max, area: true, integer: def.unit === 'count' }),
				table: { columns: ['Series', 'Latest', 'Points'], rows: lines.map((l) => [l.name, fmt(l.last), l.data.length]) }
			});
		}
		return out;
	});
	const resolutionNote = $derived(
		metrics.data ? (metrics.data.resolution === 0 ? 'Raw samples' : metrics.data.resolution === 300 ? '5-minute averages' : 'Hourly averages') : ''
	);

	// ------------------------------------------------ edit
	let editOpen = $state(false);
	let eName = $state('');
	let eLoc = $state('');
	let eRoles = $state<AgentRole[]>([]);
	let eInterval = $state(30);
	let eServer = $state<number | null>(null);
	let eBusy = $state(false);
	let eError = $state<{ message: string; hint: string } | null>(null);
	function openEdit() {
		if (!a) return;
		eName = a.name;
		eLoc = a.location;
		eRoles = [...a.roles];
		eInterval = a.interval_seconds;
		eServer = a.server_id;
		eError = null;
		editOpen = true;
	}
	async function saveEdit(e: SubmitEvent) {
		e.preventDefault();
		if (!a || !eName.trim() || eRoles.length === 0) return;
		eBusy = true;
		eError = null;
		try {
			await api.patch(`/api/v1/agents/${a.id}`, { name: eName.trim(), location: eLoc.trim(), roles: eRoles, interval_seconds: Number(eInterval), server_id: eServer });
			toast('Agent saved. It applies the change with its next report.');
			editOpen = false;
			loadDetail(true);
		} catch (err) {
			eError = errorText(err);
		} finally {
			eBusy = false;
		}
	}

	// ------------------------------------------------ revoke / delete
	let revokeOpen = $state(false);
	let revokeBusy = $state(false);
	let revokeError = $state<{ message: string; hint: string } | null>(null);
	async function revoke() {
		if (!a) return;
		revokeBusy = true;
		revokeError = null;
		try {
			await api.post(`/api/v1/agents/${a.id}/revoke`, { confirm: true });
			toast(`${a.name} revoked. Its credential no longer works.`);
			revokeOpen = false;
			loadDetail(true);
		} catch (err) {
			revokeError = errorText(err);
		} finally {
			revokeBusy = false;
		}
	}

	let deleteOpen = $state(false);
	let deleteName = $state('');
	let deleteBusy = $state(false);
	let deleteError = $state<{ message: string; hint: string } | null>(null);
	async function del(e: SubmitEvent) {
		e.preventDefault();
		if (!a || deleteName !== a.name) return;
		deleteBusy = true;
		deleteError = null;
		try {
			await api.del(`/api/v1/agents/${a.id}`, { query: { confirm: a.name } });
			toast(`${a.name} and its data were deleted.`);
			deleteOpen = false;
			await goto(resolve('infrastructure'));
		} catch (err) {
			deleteError = errorText(err);
		} finally {
			deleteBusy = false;
		}
	}
</script>

<div class="mb-3">
	<a href={resolve('infrastructure')} class="inline-flex items-center gap-1 text-sm text-muted hover:text-fg">
		<Icon name="chevron-left" size={14} /> Infrastructure
	</a>
</div>

{#if !can('infrastructure.manage')}
	<PageHeader title="Agent" />
	<Empty icon="lock" title="No permission">Infrastructure requires the infrastructure.manage permission.</Empty>
{:else if notFound}
	<PageHeader title="Agent not found" />
	<div class="card"><Empty icon="cpu" title="This agent does not exist">It may have been deleted.</Empty></div>
{:else if detail.error && !a}
	<PageHeader title="Agent" />
	<ErrorState error={detail.error} what="this agent" onretry={() => loadDetail()} />
{:else if !a}
	<div class="space-y-4" aria-hidden="true">
		<div class="skeleton h-8 w-48"></div>
		<div class="grid grid-cols-2 gap-gutter sm:grid-cols-4">{#each [0, 1, 2, 3] as i (i)}<div class="skeleton h-20"></div>{/each}</div>
	</div>
{:else}
	<PageHeader title={a.name}>
		<div class="mt-1.5 flex flex-wrap items-center gap-2 text-sm text-muted">
			<StatusChip status={a.status} />
			{#if a.location}<span>{a.location}</span>{/if}
			{#each a.roles as r (r)}<span class="badge text-muted">{ROLE_LABELS[r] ?? r}</span>{/each}
		</div>
		{#snippet actions()}
			{#if !a.revoked_at}
				<button type="button" class="btn" onclick={openEdit}><Icon name="edit" size={14} /> Edit</button>
				<button type="button" class="btn" onclick={() => { revokeError = null; revokeOpen = true; }}><Icon name="lock" size={14} /> Revoke</button>
			{/if}
			<button type="button" class="btn text-bad" onclick={() => { deleteName = ''; deleteError = null; deleteOpen = true; }}><Icon name="trash" size={14} /> Delete</button>
		{/snippet}
	</PageHeader>

	{#if a.revoked_at}
		<Notice kind="warn" class="mb-gutter" title="Revoked {formatDateTime(a.revoked_at)}">
			This agent can no longer report. Its history stays until you delete it. To monitor the host again, add a new agent.
		</Notice>
	{:else if a.status === 'enrolled'}
		<Notice kind="info" class="mb-gutter" title="Enrolled, waiting for the first report">Start the agent with the run command on the host.</Notice>
	{:else if a.status === 'offline'}
		<Notice kind="bad" class="mb-gutter" title="Offline">
			No report since {formatDateTime(a.last_seen_at)}. Check that the agent is running and can reach this server.
		</Notice>
	{/if}

	<div class="mb-gutter grid grid-cols-2 gap-gutter sm:grid-cols-4">
		<StatTile label="CPU" value={formatMetric(s.cpu, 'percent')} unavailable={s.cpu === undefined ? 'Not reported' : null} sub={s.load1 !== undefined ? `Load ${formatMetric(s.load1, 'load')}` : undefined} />
		<StatTile
			label="Memory"
			value={formatMetric(s.mem, 'percent')}
			unavailable={s.mem === undefined ? 'Not reported' : null}
			sub={s.memUsed !== undefined && s.memTotal !== undefined ? `${formatMetric(s.memUsed, 'bytes')} of ${formatMetric(s.memTotal, 'bytes')}` : undefined}
		/>
		<StatTile label="GPU" value={formatMetric(s.gpu?.value, 'percent')} unavailable={s.gpu ? null : 'Not reported'} sub={s.gpu?.label} />
		<StatTile label="Transcodes" value={String(s.transcodes ?? '')} unavailable={s.transcodes === undefined ? 'Not reported' : null} sub="Running ffmpeg processes" />
	</div>
	{#if !fresh && detail.data?.latest_at}
		<p class="help -mt-2 mb-gutter">Values from {formatDateTime(detail.data.latest_at)}.</p>
	{/if}

	<section aria-labelledby="charts-h" class="mb-6">
		<div class="mb-3 flex flex-wrap items-center gap-2">
			<h2 id="charts-h" class="flex-1 text-base font-semibold">History <span class="text-sm font-normal text-subtle">{resolutionNote}</span></h2>
			<div class="flex flex-wrap items-center gap-1 rounded-md border border-line bg-surface p-0.5" role="group" aria-label="Time range">
				{#each RANGES as r (r.id)}
					<button
						type="button"
						class="btn btn-sm border-transparent {range.id === r.id ? 'bg-accent-soft text-fg' : 'btn-ghost'}"
						aria-pressed={range.id === r.id}
						onclick={() => {
							range = r;
							loadMetrics();
						}}>{r.label}</button
					>
				{/each}
			</div>
		</div>
		{#if metrics.error && !metrics.data}
			<ErrorState error={metrics.error} what="metrics" onretry={() => loadMetrics()} />
		{:else if !metrics.data}
			<div class="grid gap-gutter lg:grid-cols-2">{#each [0, 1] as i (i)}<div class="skeleton h-64 rounded-card"></div>{/each}</div>
		{:else if charts.length === 0}
			<div class="card"><Empty icon="chart" title="No metrics in this period">{a.roles.includes('metrics') ? 'Metrics appear after the agent reports.' : 'This agent does not have the host metrics role.'}</Empty></div>
		{:else}
			<div class="grid gap-gutter lg:grid-cols-2">
				{#each charts as ch (ch.def.title)}
					<ChartCard
						title={ch.def.title}
						note={ch.def.note}
						option={ch.option}
						label="{ch.def.title} of {a.name}, {range.label}"
						table={ch.table}
						loading={metrics.loading}
						height={200}
					/>
				{/each}
			</div>
		{/if}
	</section>

	<div class="grid gap-gutter lg:grid-cols-[2fr_1fr]">
		<section class="card card-pad" aria-labelledby="caps-h">
			<h2 id="caps-h" class="mb-1 text-sm font-semibold">What this agent measures</h2>
			<p class="mb-3 text-xs text-subtle">Reported by the agent for its platform. Unsupported metrics are left out, never shown as zero.</p>
			{#if caps.length === 0}
				<p class="text-sm text-muted">No capabilities reported yet.</p>
			{:else}
				<ul class="divide-y divide-line text-sm">
					{#each caps as cp (cp.id)}
						<li class="flex gap-3 py-1.5">
							<span class="mt-0.5 {cp.supported ? 'text-ok' : 'text-subtle'}"><Icon name={cp.supported ? 'check-circle' : 'x-circle'} size={14} /></span>
							<span class="min-w-0 flex-1">
								<span class="font-medium {cp.supported ? 'text-fg' : 'text-muted'}">{capabilityLabel(cp.id)}</span>
								<span class="sr-only">{cp.supported ? 'supported' : 'not supported'}</span>
								{#if cp.source}<span class="ml-1 font-mono text-xs text-subtle">{cp.source}</span>{/if}
								{#if cp.reason}<span class="block text-xs text-muted">{cp.reason}</span>{/if}
							</span>
						</li>
					{/each}
				</ul>
			{/if}
		</section>
		<section class="card card-pad" aria-labelledby="about-h">
			<h2 id="about-h" class="mb-3 text-sm font-semibold">Details</h2>
			<dl class="kv">
				<dt>Last seen</dt><dd title={a.last_seen_at ? formatDateTime(a.last_seen_at) : undefined}>{a.last_seen_at ? relativeTime(a.last_seen_at, clock.now) : 'Never'}</dd>
				<dt>Version</dt><dd class="font-mono text-xs">{a.version || '—'}</dd>
				<dt>Host</dt><dd>{a.hostname || '—'}</dd>
				<dt>Platform</dt><dd>{a.os ? `${a.os}/${a.arch}` : '—'}</dd>
				<dt>Address</dt><dd class="font-mono text-xs">{a.last_ip || '—'}</dd>
				<dt>Reports every</dt><dd>{a.interval_seconds} s</dd>
				<dt>Media server</dt><dd>{a.server_id ? detail.data?.server_name || `Server ${a.server_id}` : 'Not linked'}</dd>
				<dt>Runs locally</dt><dd>{a.agent_roles?.length ? a.agent_roles.map((r) => ROLE_LABELS[r] ?? r).join(', ') : '—'}</dd>
				<dt>Credential</dt><dd class="font-mono text-xs">{a.credential_prefix ? `${a.credential_prefix}…` : '—'}</dd>
				<dt>Enrolled</dt><dd>{formatDateTime(a.created_at)}</dd>
			</dl>
		</section>
	</div>

	<Dialog bind:open={editOpen} title="Edit {a.name}" size="md">
		<form id="agent-edit" class="space-y-4" onsubmit={saveEdit} novalidate>
			<div>
				<label class="label" for="ag-name">Name</label>
				<input id="ag-name" class="input" maxlength="100" bind:value={eName} />
			</div>
			<div>
				<label class="label" for="ag-loc">Location</label>
				<input id="ag-loc" class="input" maxlength="96" bind:value={eLoc} />
			</div>
			<fieldset>
				<legend class="label">Roles</legend>
				<div class="flex flex-wrap gap-4">
					{#each ['metrics', 'probe'] as r (r)}
						<label class="flex items-center gap-2 text-sm">
							<input type="checkbox" class="checkbox" value={r} bind:group={eRoles} />
							{ROLE_LABELS[r as AgentRole]}
						</label>
					{/each}
				</div>
				{#if eRoles.length === 0}<p class="help text-bad!">Choose at least one role.</p>{/if}
				<p class="help">An agent started with --roles only runs the roles allowed both here and on the host.</p>
			</fieldset>
			<div class="max-w-48">
				<label class="label" for="ag-int">Report every (seconds)</label>
				<input id="ag-int" class="input" type="number" min="10" max="300" bind:value={eInterval} />
			</div>
			<div class="max-w-72">
				<label class="label" for="ag-srv">Media server</label>
				<select id="ag-srv" class="select" bind:value={eServer} aria-describedby="ag-srv-help">
					<option value={null}>Not linked</option>
					{#each detail.data?.servers ?? [] as sv (sv.id)}<option value={sv.id}>{sv.name}</option>{/each}
				</select>
				<p id="ag-srv-help" class="help">
					The server this host runs. Alerts about the agent then follow that server's notification rules and maintenance windows.
					Agents that are not linked only match rules that cover every server.
				</p>
			</div>
			{#if eError}<Notice kind="bad" title={eError.message} hint={eError.hint} />{/if}
		</form>
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (editOpen = false)}>Cancel</button>
			<button type="submit" form="agent-edit" class="btn btn-primary" disabled={eBusy || !eName.trim() || eRoles.length === 0}>{eBusy ? 'Saving…' : 'Save'}</button>
		{/snippet}
	</Dialog>

	<Dialog bind:open={revokeOpen} title="Revoke {a.name}?" size="sm">
		<p class="text-sm text-muted">
			The agent's credential stops working immediately and the agent exits. Its history is kept. This cannot be undone; to
			monitor the host again, enroll it as a new agent.
		</p>
		{#if revokeError}<Notice kind="bad" class="mt-3" title={revokeError.message} hint={revokeError.hint} />{/if}
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (revokeOpen = false)}>Cancel</button>
			<button type="button" class="btn btn-danger" onclick={revoke} disabled={revokeBusy} data-autofocus>{revokeBusy ? 'Revoking…' : 'Revoke agent'}</button>
		{/snippet}
	</Dialog>

	<Dialog bind:open={deleteOpen} title="Delete {a.name}?" size="sm">
		<form id="agent-del" class="space-y-4" onsubmit={del} novalidate>
			<Notice kind="bad" title="This deletes all of its metrics and probe results.">
				{a.revoked_at ? '' : 'The credential is invalidated as well. '}Revoke instead to keep the history.
			</Notice>
			<div>
				<label class="label" for="ag-del">Type <span class="font-mono text-fg">{a.name}</span> to confirm</label>
				<input id="ag-del" class="input" autocomplete="off" spellcheck="false" bind:value={deleteName} />
			</div>
			{#if deleteError}<Notice kind="bad" title={deleteError.message} hint={deleteError.hint} />{/if}
		</form>
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (deleteOpen = false)}>Cancel</button>
			<button type="submit" form="agent-del" class="btn btn-danger" disabled={deleteBusy || deleteName !== a.name}>{deleteBusy ? 'Deleting…' : 'Delete agent and data'}</button>
		{/snippet}
	</Dialog>
{/if}
