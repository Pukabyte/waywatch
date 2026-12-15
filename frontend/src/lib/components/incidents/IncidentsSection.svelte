<script lang="ts">
	import { untrack } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { directory } from '../../directory.svelte.ts';
	import { formatDateTime, formatDuration, relativeTime } from '../../format.ts';
	import { can } from '../../session.svelte.ts';
	import { INCIDENT_SEVERITY, TONE_TEXT } from '../../ops.ts';
	import type { Incident, IncidentSeverity } from '../../ops-types.ts';
	import { toast } from '../../toast.svelte.ts';
	import Dialog from '../Dialog.svelte';
	import Empty from '../Empty.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import ServerPicker from './ServerPicker.svelte';

	interface Props {
		onopen: (id: number) => void;
		/** Bumped by the page when an incident changes elsewhere. */
		rev: number;
	}
	let { onopen, rev }: Props = $props();
	const manage = can('incidents.manage');

	let status = $state<'' | 'open' | 'resolved'>('');
	const PAGE = 50;
	let items = $state<Incident[]>([]);
	let more = $state(false);
	const list = new Async<{ incidents: Incident[] }>();

	async function load(append = false) {
		const before = append && items.length ? items[items.length - 1].id : undefined;
		await list.run(
			(signal) => api.get<{ incidents: Incident[] }>('/api/v1/incidents', { signal, query: { status, before, limit: PAGE } }),
			{ keep: true }
		);
		if (list.data) {
			items = append ? [...items, ...list.data.incidents] : list.data.incidents;
			more = list.data.incidents.length === PAGE;
		}
	}
	// Loads on mount and again whenever the page reports a change.
	$effect(() => {
		void rev;
		untrack(() => void load());
	});

	// ---------------------------------------------------------------- create
	let createOpen = $state(false);
	let title = $state('');
	let severity = $state<IncidentSeverity>('major');
	let servers = $state<number[]>([]);
	let body = $state('');
	let isPublic = $state(false);
	let publicTitle = $state('');
	let bodyPublic = $state(false);
	let creating = $state(false);
	let createError = $state<{ message: string; hint: string } | null>(null);

	function openCreate() {
		title = '';
		severity = 'major';
		servers = [];
		body = '';
		isPublic = false;
		publicTitle = '';
		bodyPublic = false;
		createError = null;
		createOpen = true;
	}

	async function create(e: SubmitEvent) {
		e.preventDefault();
		creating = true;
		createError = null;
		try {
			const inc = await api.post<Incident>('/api/v1/incidents', {
				title,
				severity,
				server_ids: servers,
				body,
				public: isPublic,
				public_title: publicTitle,
				body_public: isPublic && bodyPublic
			});
			toast('Incident opened.');
			createOpen = false;
			await load();
			onopen(inc.id);
		} catch (err) {
			createError = errorText(err);
		} finally {
			creating = false;
		}
	}
</script>

<div class="space-y-gutter">
	<div class="flex flex-wrap items-end justify-between gap-3">
		<div>
			<label class="label" for="inc-status">Show</label>
			<select id="inc-status" class="select w-44" bind:value={status} onchange={() => load()}>
				<option value="">All incidents</option>
				<option value="open">Open</option>
				<option value="resolved">Resolved</option>
			</select>
		</div>
		{#if manage}
			<button type="button" class="btn btn-primary btn-sm" onclick={openCreate}><Icon name="plus" size={14} /> New incident</button>
		{/if}
	</div>

	<p class="text-xs text-subtle">
		Waywatch opens an incident on its own when its polls mark a server offline (two failed polls in a row) and it stays offline for two more minutes, and resolves it when the server answers again. Brief blips and maintenance windows do not open incidents.
	</p>

	{#if list.error}
		<ErrorState error={list.error} what="incidents" onretry={() => load()} />
	{:else if list.loading && items.length === 0}
		<div class="space-y-2"><div class="skeleton h-12"></div><div class="skeleton h-12"></div></div>
	{:else if items.length === 0}
		<Empty icon="check-circle" title={status === 'open' ? 'No open incidents' : 'No incidents'}>
			{manage ? 'Incidents appear here when a server becomes unreachable, or when you open one.' : 'Incidents appear here when a server becomes unreachable.'}
		</Empty>
	{:else}
		<div class="card overflow-x-auto">
			<table class="table">
				<thead>
					<tr>
						<th scope="col">Incident</th>
						<th scope="col">Servers</th>
						<th scope="col">Started</th>
						<th scope="col">Duration</th>
						<th scope="col">Status</th>
					</tr>
				</thead>
				<tbody>
					{#each items as inc (inc.id)}
						{@const sev = INCIDENT_SEVERITY[inc.severity] ?? INCIDENT_SEVERITY.major}
						<tr class="row-link" onclick={() => onopen(inc.id)}>
							<td>
								<button type="button" class="link text-left" onclick={(e) => { e.stopPropagation(); onopen(inc.id); }}>{inc.title}</button>
								<span class="mt-0.5 flex flex-wrap gap-1">
									<span class="badge {TONE_TEXT[sev.tone]}">{sev.label}</span>
									<span class="badge text-muted">{inc.origin === 'automatic' ? 'Automatic' : 'Manual'}</span>
									{#if inc.public}<span class="badge text-info">Public</span>{/if}
								</span>
							</td>
							<td class="text-sm">{(inc.server_ids ?? []).map((id) => directory.name(id)).join(', ') || '—'}</td>
							<td class="whitespace-nowrap">
								<span class="num">{formatDateTime(inc.started_at)}</span>
								<span class="block text-xs text-subtle">{relativeTime(inc.started_at)}</span>
							</td>
							<td class="num whitespace-nowrap">{formatDuration(inc.duration_ms)}</td>
							<td><span class="badge {inc.status === 'open' ? 'text-bad' : 'text-ok'}">{inc.status === 'open' ? 'Open' : 'Resolved'}</span></td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		{#if more}
			<div class="flex justify-center">
				<button type="button" class="btn btn-sm" onclick={() => load(true)} disabled={list.loading}>{list.loading ? 'Loading…' : 'Load older incidents'}</button>
			</div>
		{/if}
	{/if}
</div>

<Dialog bind:open={createOpen} title="New incident" description="For problems Waywatch cannot detect itself, such as slow remote streams or a planned outage that ran over." size="lg">
	<form id="incident-form" class="space-y-3" onsubmit={create}>
		<div>
			<label class="label" for="new-title">Internal title</label>
			<input id="new-title" class="input" bind:value={title} required maxlength="200" />
		</div>
		<div>
			<label class="label" for="new-sev">Severity</label>
			<select id="new-sev" class="select" bind:value={severity}>
				<option value="minor">Minor</option><option value="major">Major</option><option value="critical">Critical</option>
			</select>
		</div>
		<ServerPicker bind:selected={servers} legend="Affected servers" help="Leave empty for a problem that is not tied to one server." />
		<div>
			<label class="label" for="new-body">First update (optional)</label>
			<textarea id="new-body" class="textarea font-sans text-sm" bind:value={body} maxlength="5000"></textarea>
		</div>
		<label class="flex items-center gap-2 text-sm text-fg">
			<input type="checkbox" class="checkbox" bind:checked={isPublic} /> Show on the public status page
		</label>
		{#if isPublic}
			<div class="space-y-3 rounded-md border border-line p-3">
				<div>
					<label class="label" for="new-ptitle">Public title</label>
					<input id="new-ptitle" class="input" bind:value={publicTitle} maxlength="200" placeholder="Service disruption" />
				</div>
				<label class="flex items-center gap-2 text-sm text-fg">
					<input type="checkbox" class="checkbox" bind:checked={bodyPublic} /> Publish the first update too
				</label>
				<p class="help">The internal title and unpublished updates are never shown publicly.</p>
			</div>
		{/if}
		{#if createError}<Notice kind="bad" title={createError.message} hint={createError.hint} />{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (createOpen = false)}>Cancel</button>
		<button type="submit" form="incident-form" class="btn btn-primary" disabled={creating}>{creating ? 'Opening…' : 'Open incident'}</button>
	{/snippet}
</Dialog>
