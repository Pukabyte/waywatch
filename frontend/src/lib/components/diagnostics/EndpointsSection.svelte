<script lang="ts">
	import { onMount } from 'svelte';
	import { api, ApiError, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { directory } from '../../directory.svelte.ts';
	import { formatBytes, humanize, relativeTime } from '../../format.ts';
	import { endpointForm, endpointInput, type EndpointForm } from '../../ops.ts';
	import type { Endpoint, EndpointResult, LimitsInfo, ResultSummary } from '../../ops-types.ts';
	import { toast } from '../../toast.svelte.ts';
	import Dialog from '../Dialog.svelte';
	import Empty from '../Empty.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import EndpointResultView from './EndpointResultView.svelte';

	const limits = new Async<LimitsInfo>();
	const list = new Async<{ endpoints: Endpoint[] }>();

	function load() {
		void list.run((signal) => api.get<{ endpoints: Endpoint[] }>('/api/v1/diagnostics/endpoints', { signal }), { keep: true });
	}
	onMount(() => {
		void limits.run((signal) => api.get<LimitsInfo>('/api/v1/diagnostics/limits', { signal }));
		load();
	});

	const byServer = $derived.by(() => {
		const groups = new Map<number, Endpoint[]>();
		for (const e of list.data?.endpoints ?? []) {
			const g = groups.get(e.server_id) ?? [];
			g.push(e);
			groups.set(e.server_id, g);
		}
		return [...groups.entries()];
	});

	// ---------------------------------------------------------------- editor
	let editOpen = $state(false);
	let editing = $state<Endpoint | null>(null);
	let form = $state<EndpointForm | null>(null);
	let saving = $state(false);
	let saveError = $state<{ message: string; hint: string } | null>(null);

	function openEditor(e: Endpoint | null) {
		if (!limits.data) return;
		editing = e;
		form = endpointForm(limits.data.default, e ?? undefined);
		if (!e && directory.options.length === 1) form.server_id = directory.options[0].id;
		saveError = null;
		editOpen = true;
	}

	async function save(ev: SubmitEvent) {
		ev.preventDefault();
		if (!form) return;
		saving = true;
		saveError = null;
		try {
			const body = endpointInput(form);
			if (editing) await api.patch<Endpoint>(`/api/v1/diagnostics/endpoints/${editing.id}`, body);
			else await api.post<Endpoint>('/api/v1/diagnostics/endpoints', body);
			toast(editing ? 'Endpoint saved.' : 'Endpoint added.');
			editOpen = false;
			load();
		} catch (err) {
			saveError = errorText(err);
		} finally {
			saving = false;
		}
	}

	// ---------------------------------------------------------------- running
	let running = $state<Record<number, boolean>>({});
	let resultOpen = $state(false);
	let resultFor = $state<Endpoint | null>(null);
	let shown = $state<EndpointResult | null>(null);
	const history = new Async<{ results: ResultSummary[] }>();

	async function run(e: Endpoint) {
		running[e.id] = true;
		try {
			const res = await api.post<EndpointResult>(`/api/v1/diagnostics/endpoints/${e.id}/run`, {});
			toast(res.ok ? `${e.label}: test finished.` : `${e.label}: test failed.`, res.ok ? 'ok' : 'bad');
			openResults(e, res);
			load();
		} catch (err) {
			const t = errorText(err);
			const wait = err instanceof ApiError && err.retryAfter ? ` Try again in ${err.retryAfter} s.` : '';
			toast(t.message + wait, 'bad');
		} finally {
			running[e.id] = false;
		}
	}

	function openResults(e: Endpoint, latest?: EndpointResult) {
		resultFor = e;
		shown = latest ?? e.last_result?.result ?? null;
		resultOpen = true;
		void history.run((signal) => api.get<{ results: ResultSummary[] }>(`/api/v1/diagnostics/endpoints/${e.id}/results`, { signal }));
	}

	// ---------------------------------------------------------------- delete
	let delOpen = $state(false);
	let delTarget = $state<Endpoint | null>(null);
	let delBusy = $state(false);
	let delError = $state<{ message: string; hint: string } | null>(null);

	async function remove() {
		if (!delTarget) return;
		delBusy = true;
		delError = null;
		try {
			await api.del(`/api/v1/diagnostics/endpoints/${delTarget.id}`, { query: { confirm: 'true' } });
			toast('Endpoint deleted.');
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
	<Notice kind="info" title="Observed from the Waywatch host">
		Tests measure the path from the machine running Waywatch to the endpoint: DNS, connection, TLS and certificate, first byte, CDN headers, range support and a short throughput test with one and with several connections. Viewers on other networks will see different numbers. Every test stops at its byte, time and bandwidth limits, and Waywatch never downloads media on its own: it only fetches the test path you configure.
	</Notice>

	<div class="flex flex-wrap items-center justify-between gap-2">
		{#if limits.data}
			<p class="text-xs text-subtle">
				Maximum per test: {formatBytes(limits.data.maximum.max_bytes)}, {limits.data.maximum.max_seconds} s,
				{limits.data.maximum.parallel} connections, {limits.data.maximum.max_mbps} Mbit/s.
				{#if !limits.data.private_targets_allowed}
					Your endpoints can only reach public addresses; private and loopback targets need the servers.manage permission.
				{/if}
			</p>
		{:else}<span></span>{/if}
		<button type="button" class="btn btn-primary btn-sm" onclick={() => openEditor(null)} disabled={!limits.data || directory.options.length === 0}>
			<Icon name="plus" size={14} /> Add endpoint
		</button>
	</div>

	{#if list.error}
		<ErrorState error={list.error} what="test endpoints" onretry={load} />
	{:else if list.loading && !list.data}
		<div class="space-y-2"><div class="skeleton h-16"></div><div class="skeleton h-16"></div></div>
	{:else if byServer.length === 0}
		<Empty icon="globe" title="No test endpoints">
			Add the public address, CDN or reverse proxy viewers use to reach a server, and a small test file on it for the throughput test.
		</Empty>
	{:else}
		{#each byServer as [sid, eps] (sid)}
			<section class="card" aria-label={directory.name(sid)}>
				<header class="border-b border-line px-pad py-2.5"><h2 class="text-sm font-semibold text-fg">{directory.name(sid)}</h2></header>
				<ul class="divide-y divide-line">
					{#each eps as e (e.id)}
						{@const last = e.last_result}
						<li class="flex flex-wrap items-center gap-3 px-pad py-3">
							<div class="min-w-0 flex-1">
								<p class="text-sm font-medium text-fg">
									{e.label} <span class="badge text-muted">{humanize(e.kind)}</span>
									{#if e.allow_private}<span class="badge text-info" title="Saved by an account that may add media servers">Private targets allowed</span>{/if}
								</p>
								<p class="truncate font-mono text-xs text-subtle">{e.url}{e.test_path ? ` · test file ${e.test_path}` : ' · no test file'}</p>
								<p class="text-xs text-subtle">
									{#if last}
										Last test {relativeTime(last.ts)}:
										<span class={last.ok ? 'text-ok' : 'text-bad'}>{last.ok ? 'passed' : 'failed'}</span>
									{:else}
										Not tested yet
									{/if}
								</p>
							</div>
							<div class="flex flex-wrap gap-1">
								<button type="button" class="btn btn-sm" onclick={() => run(e)} disabled={running[e.id]} aria-busy={running[e.id] || undefined}>
									<Icon name="play" size={14} /> {running[e.id] ? 'Testing…' : 'Run test'}<span class="sr-only"> {e.label}</span>
								</button>
								<button type="button" class="btn btn-ghost btn-sm" onclick={() => openResults(e)} disabled={!last}>
									Results<span class="sr-only"> of {e.label}</span>
								</button>
								<button type="button" class="btn btn-ghost btn-sm" onclick={() => openEditor(e)} disabled={!limits.data}>
									<Icon name="edit" size={14} /> Edit<span class="sr-only"> {e.label}</span>
								</button>
								<button type="button" class="btn btn-ghost btn-sm" onclick={() => { delTarget = e; delError = null; delOpen = true; }}>
									<Icon name="trash" size={14} /> Delete<span class="sr-only"> {e.label}</span>
								</button>
							</div>
						</li>
					{/each}
				</ul>
			</section>
		{/each}
	{/if}
</div>

<Dialog bind:open={editOpen} title={editing ? 'Edit endpoint' : 'Add endpoint'} description="Tests run only when you start them." size="lg">
	{#if form && limits.data}
		{@const max = limits.data.maximum}
		<form id="endpoint-form" class="grid gap-3 sm:grid-cols-2" onsubmit={save}>
			<div>
				<label class="label" for="ep-server">Server</label>
				<select id="ep-server" class="select" bind:value={form.server_id} required disabled={Boolean(editing)}>
					<option value={null} disabled>Choose a server</option>
					{#each directory.options as o (o.id)}<option value={o.id}>{o.name}</option>{/each}
				</select>
			</div>
			<div>
				<label class="label" for="ep-kind">Kind</label>
				<select id="ep-kind" class="select" bind:value={form.kind}>
					{#each limits.data.kinds as k (k)}<option value={k}>{k === 'cdn' ? 'CDN' : humanize(k)}</option>{/each}
				</select>
			</div>
			<div class="sm:col-span-2">
				<label class="label" for="ep-label">Label</label>
				<input id="ep-label" class="input" bind:value={form.label} required maxlength="100" placeholder="Public address" />
			</div>
			<div class="sm:col-span-2">
				<label class="label" for="ep-url">URL</label>
				<input id="ep-url" class="input font-mono" type="url" bind:value={form.url} required placeholder="https://media.example.com" />
				<p class="help">The address viewers use. Only http and https; redirects are reported, not followed.</p>
			</div>
			<div class="sm:col-span-2">
				<label class="label" for="ep-path">Test file path (optional)</label>
				<input id="ep-path" class="input font-mono" bind:value={form.test_path} placeholder="/speedtest/16MB.bin" />
				<p class="help">A static file you host on the same address for the range and throughput tests. Without it, only connection, TLS and first-byte timing are measured.</p>
			</div>
			<div>
				<label class="label" for="ep-bytes">Byte limit (MiB)</label>
				<input id="ep-bytes" class="input num" type="number" min="0.25" step="0.25" max={max.max_bytes / 1048576} bind:value={form.max_mib} required />
			</div>
			<div>
				<label class="label" for="ep-secs">Time limit (seconds)</label>
				<input id="ep-secs" class="input num" type="number" min="2" max={max.max_seconds} bind:value={form.max_seconds} required />
			</div>
			<div>
				<label class="label" for="ep-par">Parallel connections</label>
				<input id="ep-par" class="input num" type="number" min="2" max={max.parallel} bind:value={form.parallel} required />
			</div>
			<div>
				<label class="label" for="ep-mbps">Bandwidth limit (Mbit/s)</label>
				<input id="ep-mbps" class="input num" type="number" min="1" max={max.max_mbps} bind:value={form.max_mbps} required />
			</div>
			{#if saveError}<Notice kind="bad" class="sm:col-span-2" title={saveError.message} hint={saveError.hint} />{/if}
		</form>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (editOpen = false)}>Cancel</button>
		<button type="submit" form="endpoint-form" class="btn btn-primary" disabled={saving}>{saving ? 'Saving…' : 'Save'}</button>
	{/snippet}
</Dialog>

<Dialog bind:open={resultOpen} title={resultFor ? `${resultFor.label} test results` : 'Test results'} variant="drawer">
	<div class="space-y-4">
		{#if shown}
			<EndpointResultView result={shown} />
		{:else}
			<p class="text-sm text-muted">Choose a result below.</p>
		{/if}
		<section aria-labelledby="ep-history">
			<h3 id="ep-history" class="eyebrow mb-2">Earlier results</h3>
			{#if history.error}
				<ErrorState error={history.error} what="earlier results" compact />
			{:else if (history.data?.results ?? []).length === 0}
				<p class="text-sm text-muted">{history.loading ? 'Loading…' : 'None stored.'}</p>
			{:else}
				<ul class="space-y-1">
					{#each history.data?.results ?? [] as h (h.id)}
						<li>
							<button type="button" class="flex w-full items-center gap-2 rounded-md px-2 py-1 text-left text-sm hover:bg-hover" onclick={() => (shown = h.result ?? null)} aria-current={shown?.started_at === h.ts ? 'true' : undefined}>
								<span class={h.ok ? 'text-ok' : 'text-bad'}>{h.ok ? 'Passed' : 'Failed'}</span>
								<span class="num text-muted">{relativeTime(h.ts)}</span>
								{#if h.result?.throughput?.single}<span class="num ml-auto text-xs text-subtle">{h.result.throughput.single.mbps.toFixed(1)} Mbit/s</span>{/if}
							</button>
						</li>
					{/each}
				</ul>
			{/if}
		</section>
	</div>
</Dialog>

<Dialog bind:open={delOpen} title="Delete endpoint?" size="sm">
	<p class="text-sm text-muted"><span class="font-medium text-fg">{delTarget?.label}</span> and its stored results will be deleted.</p>
	{#if delError}<Notice kind="bad" class="mt-3" title={delError.message} hint={delError.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (delOpen = false)}>Cancel</button>
		<button type="button" class="btn btn-danger" onclick={remove} disabled={delBusy} data-autofocus>{delBusy ? 'Deleting…' : 'Delete endpoint'}</button>
	{/snippet}
</Dialog>
