<script lang="ts">
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import { type Agent, type ProbeKindInfo, type ProbeList, type ProbeView } from '../../infra.ts';
	import Dialog from '../Dialog.svelte';
	import Empty from '../Empty.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import ProbeEditor from './ProbeEditor.svelte';
	import ProbeResults from './ProbeResults.svelte';
	import StatusChip from './StatusChip.svelte';

	const list = new Async<ProbeList>();
	const kinds = new Async<ProbeKindInfo[]>();
	const agents = new Async<Agent[]>();

	function load(keep = false) {
		void list.run((signal) => api.get<ProbeList>('/api/v1/probes', { signal }), { keep });
	}

	onMount(() => {
		load();
		void kinds.run((signal) => api.get<{ kinds: ProbeKindInfo[] }>('/api/v1/probes/kinds', { signal }).then((r) => r.kinds ?? []));
		void agents.run((signal) => api.get<{ agents: Agent[] }>('/api/v1/agents', { signal }).then((r) => r.agents ?? []));
		const t = setInterval(() => {
			if (document.visibilityState === 'visible') load(true);
		}, 30_000);
		return () => clearInterval(t);
	});

	const kindLabel = (k: string) => kinds.data?.find((x) => x.kind === k)?.label ?? k;
	const unavailable = $derived((kinds.data ?? []).filter((k) => !k.available));
	const healthy = $derived((list.data?.checks ?? []).filter((c) => c.status === 'ok').length);
	const attention = $derived((list.data?.checks ?? []).filter((c) => c.status === 'partial' || c.status === 'down').length);
	const locations = $derived(
		new Set((list.data?.checks ?? []).flatMap((c) => (c.regions ?? []).map((r) => r.location).filter(Boolean))).size
	);

	let editOpen = $state(false);
	let editing = $state<ProbeView | null>(null);
	let editKey = $state(0);
	function openEditor(c: ProbeView | null) {
		editing = c;
		editKey++;
		editOpen = true;
	}

	let viewing = $state<ProbeView | null>(null);
	let viewOpen = $state(false);

	let deleting = $state<ProbeView | null>(null);
	let deleteOpen = $state(false);
	let deleteBusy = $state(false);
	let deleteError = $state<{ message: string; hint: string } | null>(null);

	async function confirmDelete() {
		if (!deleting) return;
		deleteBusy = true;
		deleteError = null;
		try {
			await api.del(`/api/v1/probes/${deleting.id}`);
			toast(`Check “${deleting.name}” deleted.`);
			deleteOpen = false;
			load(true);
		} catch (err) {
			deleteError = errorText(err);
		} finally {
			deleteBusy = false;
		}
	}
</script>

<div class="mb-3 flex flex-wrap items-center gap-2">
	<p class="flex-1 text-sm text-muted">
		Checks run on probe agents. Status is kept per location: when only some locations fail, the check is “Partial”, not
		down.
	</p>
	<button type="button" class="btn btn-primary" disabled={!kinds.data} onclick={() => openEditor(null)}>
		<Icon name="plus" size={14} /> Add check
	</button>
</div>

{#if list.error && !list.data}
	<ErrorState error={list.error} what="probe checks" onretry={() => load()} />
{:else if !list.data}
	<div class="space-y-2"><div class="skeleton h-12"></div><div class="skeleton h-12"></div></div>
{:else if list.data.checks.length === 0}
	<div class="card">
		<Empty icon="signal" title="No checks yet">
			Add HTTP, DNS, TCP, latency, TLS certificate, range or throughput checks against your media servers and run them
			from every probe location.
		</Empty>
	</div>
{:else}
	<section class="card mb-gutter overflow-hidden" aria-label="Probe coverage">
		<div class="grid divide-y divide-line sm:grid-cols-3 sm:divide-x sm:divide-y-0">
			<div class="px-pad py-3">
				<p class="eyebrow">Healthy checks</p>
				<p class="num mt-1 text-2xl font-semibold tracking-tight text-fg">{healthy}<span class="text-base font-normal text-muted">{' '}/ {list.data.checks.length}</span></p>
			</div>
			<div class="px-pad py-3">
				<p class="eyebrow">Needs attention</p>
				<p class="num mt-1 text-2xl font-semibold tracking-tight {attention ? 'text-warn' : 'text-fg'}">{attention}</p>
				<p class="text-xs text-muted">partial or down checks</p>
			</div>
			<div class="px-pad py-3">
				<p class="eyebrow">Probe locations</p>
				<p class="num mt-1 text-2xl font-semibold tracking-tight text-fg">{locations}</p>
				<p class="text-xs text-muted">assigned across these checks</p>
			</div>
		</div>
	</section>
	<div class="card overflow-x-auto">
		<table class="table">
			<caption class="sr-only">Probe checks</caption>
			<thead>
				<tr>
					<th scope="col">Check</th>
					<th scope="col">Status</th>
					<th scope="col">Locations</th>
					<th scope="col">Every</th>
					<th scope="col"><span class="sr-only">Actions</span></th>
				</tr>
			</thead>
			<tbody>
				{#each list.data.checks as c (c.id)}
					<tr class="hover:bg-hover">
						<th scope="row" class="max-w-md font-normal">
							<button type="button" class="text-left font-medium text-fg hover:underline" onclick={() => { viewing = c; viewOpen = true; }}>
								{c.name}
							</button>
							<span class="block truncate font-mono text-xs text-subtle" title={c.target}>{kindLabel(c.kind)} · {c.target}</span>
							{#if c.server_name}<span class="block text-xs text-muted">{c.server_name}</span>{/if}
						</th>
						<td><StatusChip status={c.status} /></td>
						<td>
							<div class="flex flex-wrap gap-1">
								{#each c.regions ?? [] as r (r.location)}
									{@const tone = r.status === 'ok' ? 'text-ok' : r.status === 'down' ? 'text-bad' : r.status === 'partial' ? 'text-warn' : 'text-subtle'}
									<span class="badge {tone}" title="{r.location || 'No location'}: {r.status}">
										{r.location || 'No location'}<span class="sr-only">: {r.status}</span>
									</span>
								{:else}
									<span class="text-xs text-subtle">No probe agents</span>
								{/each}
							</div>
						</td>
						<td class="num whitespace-nowrap text-muted">{c.interval_seconds >= 3600 && c.interval_seconds % 3600 === 0 ? `${c.interval_seconds / 3600} h` : c.interval_seconds >= 60 && c.interval_seconds % 60 === 0 ? `${c.interval_seconds / 60} min` : `${c.interval_seconds} s`}</td>
						<td class="text-right whitespace-nowrap">
							<button type="button" class="btn btn-ghost btn-sm" onclick={() => { viewing = c; viewOpen = true; }}>
								<Icon name="chart" size={14} /> Results<span class="sr-only"> of {c.name}</span>
							</button>
							<button type="button" class="btn btn-ghost btn-sm" disabled={!kinds.data} onclick={() => openEditor(c)}>
								<Icon name="edit" size={14} /> Edit<span class="sr-only"> {c.name}</span>
							</button>
							<button
								type="button"
								class="btn btn-ghost btn-sm text-bad hover:text-bad"
								onclick={() => { deleting = c; deleteError = null; deleteOpen = true; }}
							>
								<Icon name="trash" size={14} /> Delete<span class="sr-only"> {c.name}</span>
							</button>
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
{/if}

{#if unavailable.length}
	<div class="mt-4 space-y-2">
		{#each unavailable as k (k.kind)}
			<Notice kind="info" title="{k.label}: not available">{k.reason}</Notice>
		{/each}
	</div>
{/if}

<Dialog bind:open={editOpen} title={editing ? `Edit ${editing.name}` : 'Add a check'} size="lg" onclose={() => (editing = null)}>
	{#key editKey}
		{#if kinds.data}
			<ProbeEditor
				check={editing}
				kinds={kinds.data}
				servers={list.data?.servers ?? []}
				agents={agents.data ?? []}
				onsaved={(c) => {
					editOpen = false;
					toast(`Check “${c.name}” saved. Agents pick it up within a minute.`);
					load(true);
				}}
				oncancel={() => (editOpen = false)}
			/>
		{/if}
	{/key}
</Dialog>

<Dialog bind:open={viewOpen} title={viewing?.name ?? 'Results'} description={viewing ? `${kindLabel(viewing.kind)} · ${viewing.target}` : undefined} variant="drawer" onclose={() => (viewing = null)}>
	{#if viewing}
		{#key viewing.id}<ProbeResults check={viewing} />{/key}
	{/if}
</Dialog>

<Dialog bind:open={deleteOpen} title="Delete check?" size="sm" onclose={() => (deleting = null)}>
	<p class="text-sm text-muted">“{deleting?.name}” and its results are deleted. Agents stop running it.</p>
	{#if deleteError}<Notice kind="bad" class="mt-3" title={deleteError.message} hint={deleteError.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (deleteOpen = false)}>Cancel</button>
		<button type="button" class="btn btn-danger" onclick={confirmDelete} disabled={deleteBusy} data-autofocus>
			{deleteBusy ? 'Deleting…' : 'Delete check'}
		</button>
	{/snippet}
</Dialog>
