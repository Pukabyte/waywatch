<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { clock } from '../../clock.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import { formatDateTime, relativeTime } from '../../format.ts';
	import { formatMetric, ROLE_LABELS, summarize, type AgentWithLatest, type Enrollment } from '../../infra.ts';
	import Empty from '../Empty.svelte';
	import { TableSort } from '../../sort.svelte.ts';
	import SortHeader from '../SortHeader.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import EnrollDialog from './EnrollDialog.svelte';
	import StatusChip from './StatusChip.svelte';

	const agents = new Async<AgentWithLatest[]>();
	const enrollments = new Async<Enrollment[]>();
	let enrollOpen = $state(false);

	function load(keep = false) {
		void agents.run((signal) => api.get<{ agents: AgentWithLatest[] }>('/api/v1/agents', { signal }).then((r) => r.agents ?? []), { keep });
		void enrollments.run(
			(signal) => api.get<{ enrollments: Enrollment[] }>('/api/v1/agents/enrollments', { signal }).then((r) => r.enrollments ?? []),
			{ keep }
		);
	}

	onMount(() => {
		load();
		const t = setInterval(() => {
			if (document.visibilityState === 'visible') load(true);
		}, 30_000);
		return () => clearInterval(t);
	});

	const pending = $derived((enrollments.data ?? []).filter((e) => e.used_at === null));
	const online = $derived((agents.data ?? []).filter((a) => a.status === 'online').length);
	const metricHosts = $derived(
		(agents.data ?? []).filter((a) => a.status !== 'revoked' && (a.roles ?? []).includes('metrics')).length
	);
	const probeHosts = $derived(
		(agents.data ?? []).filter((a) => a.status !== 'revoked' && (a.roles ?? []).includes('probe')).length
	);

	async function removeEnrollment(e: Enrollment) {
		try {
			await api.del(`/api/v1/agents/enrollments/${e.id}`);
			toast(`Enrollment token “${e.name}” deleted.`);
			load(true);
		} catch (err) {
			const t = errorText(err);
			toast(`${t.message}${t.hint ? ` ${t.hint}` : ''}`, 'bad', 8000);
		}
	}

	function href(id: number) {
		return resolve(`infrastructure/agents/${id}`);
	}
	const sort = new TableSort<AgentWithLatest>({
		name: (a) => a.name,
		status: (a) => a.status,
		cpu: (a) => summarize(a.latest).cpu,
		mem: (a) => summarize(a.latest).mem,
		disk: (a) => summarize(a.latest).disk?.value,
		gpu: (a) => summarize(a.latest).gpu?.value,
		transcodes: (a) => summarize(a.latest).transcodes,
		seen: (a) => a.last_seen_at,
		version: (a) => a.version
	});
</script>

<div class="mb-3 flex flex-wrap items-center gap-2">
	<p class="flex-1 text-sm text-muted">
		Agents run on your hosts and report to Waywatch over HTTPS. Waywatch works without any.
	</p>
	<button type="button" class="btn btn-primary" onclick={() => (enrollOpen = true)}>
		<Icon name="plus" size={14} /> Add agent
	</button>
</div>

{#if agents.error && !agents.data}
	<ErrorState error={agents.error} what="agents" onretry={() => load()} />
{:else if !agents.data}
	<div class="space-y-2"><div class="skeleton h-12"></div><div class="skeleton h-12"></div></div>
{:else if agents.data.length === 0}
	<div class="card">
		<Empty icon="cpu" title="No agents yet">
			Add an agent to collect CPU, memory, disk, network and GPU metrics from your media hosts, or to run checks from
			other locations.
			{#snippet action()}
				<button type="button" class="btn btn-primary" onclick={() => (enrollOpen = true)}><Icon name="plus" size={14} /> Add agent</button>
			{/snippet}
		</Empty>
	</div>
{:else}
	<section class="card mb-gutter overflow-hidden" aria-label="Agent coverage">
		<div class="grid divide-y divide-line sm:grid-cols-3 sm:divide-x sm:divide-y-0">
			<div class="px-pad py-3">
				<p class="eyebrow">Online agents</p>
				<p class="num mt-1 text-2xl font-semibold tracking-tight text-fg">{online}<span class="text-base font-normal text-muted">{' '}/ {agents.data.length}</span></p>
			</div>
			<div class="px-pad py-3">
				<p class="eyebrow">Metrics coverage</p>
				<p class="num mt-1 text-2xl font-semibold tracking-tight text-fg">{metricHosts}</p>
				<p class="text-xs text-muted">agents enabled for metrics</p>
			</div>
			<div class="px-pad py-3">
				<p class="eyebrow">Probe coverage</p>
				<p class="num mt-1 text-2xl font-semibold tracking-tight text-fg">{probeHosts}</p>
				<p class="text-xs text-muted">agents enabled for probes</p>
			</div>
		</div>
	</section>
	<div class="card overflow-x-auto">
		<table class="table">
			<caption class="sr-only">Agents</caption>
			<thead>
				<tr>
					<SortHeader key="name" sort={sort.current} onsort={sort.toggle}>Agent</SortHeader>
					<SortHeader key="status" sort={sort.current} onsort={sort.toggle}>Status</SortHeader>
					<th scope="col">Roles</th>
					<SortHeader key="cpu" sort={sort.current} onsort={sort.toggle} num>CPU</SortHeader>
					<SortHeader key="mem" sort={sort.current} onsort={sort.toggle} num>Memory</SortHeader>
					<SortHeader key="disk" sort={sort.current} onsort={sort.toggle} num>Fullest disk</SortHeader>
					<SortHeader key="gpu" sort={sort.current} onsort={sort.toggle} num>GPU</SortHeader>
					<SortHeader key="transcodes" sort={sort.current} onsort={sort.toggle} num>Transcodes</SortHeader>
					<SortHeader key="seen" sort={sort.current} onsort={sort.toggle} first="desc">Last seen</SortHeader>
					<SortHeader key="version" sort={sort.current} onsort={sort.toggle}>Version</SortHeader>
				</tr>
			</thead>
			<tbody>
				{#each sort.apply(agents.data) as a (a.id)}
					{@const s = summarize(a.latest)}
					{@const fresh = a.status === 'online'}
					<tr class="row-link" onclick={() => goto(href(a.id))}>
						<th scope="row" class="font-normal">
							<a href={href(a.id)} class="font-medium text-fg hover:underline" onclick={(e) => e.stopPropagation()}>{a.name}</a>
							<span class="block text-xs text-subtle">
								{[a.location, a.hostname, a.os && `${a.os}/${a.arch}`].filter(Boolean).join(' · ') || '—'}
							</span>
						</th>
						<td><StatusChip status={a.status} /></td>
						<td>
							<div class="flex flex-wrap gap-1">
								{#each a.roles as r (r)}<span class="badge text-muted">{ROLE_LABELS[r] ?? r}</span>{/each}
							</div>
						</td>
						<td class="num text-right {fresh ? '' : 'text-subtle'}">{formatMetric(s.cpu, 'percent')}</td>
						<td class="num text-right {fresh ? '' : 'text-subtle'}">{formatMetric(s.mem, 'percent')}</td>
						<td class="num text-right {fresh ? '' : 'text-subtle'}" title={s.disk?.label}>{formatMetric(s.disk?.value, 'percent')}</td>
						<td class="num text-right {fresh ? '' : 'text-subtle'}" title={s.gpu?.label}>{formatMetric(s.gpu?.value, 'percent')}</td>
						<td class="num text-right {fresh ? '' : 'text-subtle'}">{s.transcodes === undefined ? '—' : s.transcodes}</td>
						<td class="whitespace-nowrap text-muted" title={a.last_seen_at ? formatDateTime(a.last_seen_at) : undefined}>
							{a.last_seen_at ? relativeTime(a.last_seen_at, clock.now) : 'Never'}
						</td>
						<td class="font-mono text-xs text-muted">{a.version || '—'}</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
	<p class="help mt-2">Values are from the latest report; “—” means the agent does not measure it on that host.</p>
{/if}

{#if pending.length > 0}
	<section class="mt-6" aria-labelledby="pending-h">
		<h2 id="pending-h" class="mb-2 text-sm font-semibold">Unused enrollment tokens</h2>
		<div class="card overflow-x-auto">
			<table class="table">
				<thead>
					<tr>
						<th scope="col">Name</th>
						<th scope="col">Token</th>
						<th scope="col">Location</th>
						<th scope="col">Roles</th>
						<th scope="col">Expires</th>
						<th scope="col"><span class="sr-only">Actions</span></th>
					</tr>
				</thead>
				<tbody>
					{#each pending as e (e.id)}
						{@const expired = e.expires_at < clock.now}
						<tr>
							<td class="font-medium">{e.name}</td>
							<td class="font-mono text-xs text-muted">{e.prefix}…</td>
							<td class="text-muted">{e.location || '—'}</td>
							<td class="text-muted">{e.roles.map((r) => ROLE_LABELS[r] ?? r).join(', ')}</td>
							<td class="whitespace-nowrap {expired ? 'text-bad' : 'text-muted'}">
								{expired ? 'Expired' : relativeTime(e.expires_at, clock.now)}
							</td>
							<td class="text-right">
								<button type="button" class="btn btn-ghost btn-sm" onclick={() => removeEnrollment(e)}>
									<Icon name="trash" size={14} /> Delete<span class="sr-only"> token {e.name}</span>
								</button>
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	</section>
{/if}

<EnrollDialog bind:open={enrollOpen} oncreated={() => load(true)} />
