<script lang="ts">
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { directory } from '../../directory.svelte.ts';
	import { formatDateTime, formatDuration } from '../../format.ts';
	import { can, session } from '../../session.svelte.ts';
	import { fromLocalInput, toLocalInput, windowServers } from '../../ops.ts';
	import type { MaintenanceWindow } from '../../ops-types.ts';
	import { toast } from '../../toast.svelte.ts';
	import Dialog from '../Dialog.svelte';
	import Empty from '../Empty.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import ServerPicker from './ServerPicker.svelte';

	const manage = can('incidents.manage');
	let scope = $state<'upcoming' | 'all'>('upcoming');
	const list = new Async<{ windows: MaintenanceWindow[] }>();
	function load() {
		void list.run((signal) => api.get<{ windows: MaintenanceWindow[] }>('/api/v1/maintenance', { signal, query: { scope } }), { keep: true });
	}
	onMount(load);

	const STATE: Record<string, { label: string; cls: string }> = {
		active: { label: 'In progress', cls: 'text-info' },
		scheduled: { label: 'Scheduled', cls: 'text-muted' },
		ended: { label: 'Ended', cls: 'text-subtle' }
	};

	// ---------------------------------------------------------------- editor
	let editOpen = $state(false);
	let editing = $state<MaintenanceWindow | null>(null);
	let title = $state('');
	let description = $state('');
	let starts = $state('');
	let ends = $state('');
	let everyServer = $state(true);
	let servers = $state<number[]>([]);
	let isPublic = $state(false);
	let saving = $state(false);
	let saveError = $state<{ message: string; hint: string } | null>(null);

	function openEditor(w: MaintenanceWindow | null) {
		editing = w;
		const now = Date.now();
		title = w?.title ?? '';
		description = w?.description ?? '';
		starts = toLocalInput(w?.starts_at ?? now);
		ends = toLocalInput(w?.ends_at ?? now + 3_600_000);
		// Accounts limited to some servers cannot schedule maintenance for all.
		everyServer = w ? w.server_ids === null : !scoped;
		servers = [...(w?.server_ids ?? [])];
		isPublic = w?.public ?? false;
		saveError = null;
		editOpen = true;
	}
	const scoped = $derived(Boolean(session.principal?.server_scope));

	async function save(e: SubmitEvent) {
		e.preventDefault();
		const s = fromLocalInput(starts);
		const en = fromLocalInput(ends);
		if (s === null || en === null) {
			saveError = { message: 'Enter a start and an end.', hint: '' };
			return;
		}
		saving = true;
		saveError = null;
		const body = { title, description, starts_at: s, ends_at: en, server_ids: everyServer ? null : servers, public: isPublic };
		try {
			if (editing) await api.patch<MaintenanceWindow>(`/api/v1/maintenance/${editing.id}`, body);
			else await api.post<MaintenanceWindow>('/api/v1/maintenance', body);
			toast(editing ? 'Maintenance window saved.' : 'Maintenance window scheduled.');
			editOpen = false;
			load();
		} catch (err) {
			saveError = errorText(err);
		} finally {
			saving = false;
		}
	}

	// ---------------------------------------------------------------- delete
	let delOpen = $state(false);
	let delTarget = $state<MaintenanceWindow | null>(null);
	let delBusy = $state(false);
	let delError = $state<{ message: string; hint: string } | null>(null);
	async function remove() {
		if (!delTarget) return;
		delBusy = true;
		delError = null;
		try {
			await api.del(`/api/v1/maintenance/${delTarget.id}`, { query: { confirm: 'true' } });
			toast('Maintenance window deleted.');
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
	<div class="flex flex-wrap items-end justify-between gap-3">
		<div>
			<label class="label" for="mw-scope">Show</label>
			<select id="mw-scope" class="select w-52" bind:value={scope} onchange={load}>
				<option value="upcoming">In progress and scheduled</option>
				<option value="all">All, including ended</option>
			</select>
		</div>
		{#if manage}
			<button type="button" class="btn btn-primary btn-sm" onclick={() => openEditor(null)}><Icon name="plus" size={14} /> Schedule maintenance</button>
		{/if}
	</div>
	<p class="text-xs text-subtle">
		During a window, servers it covers do not open automatic incidents and server offline or restored notifications are suppressed (recorded in the delivery log as suppressed for maintenance). Maintenance time is left out of uptime.
	</p>

	{#if list.error}
		<ErrorState error={list.error} what="maintenance windows" onretry={load} />
	{:else if list.loading && !list.data}
		<div class="skeleton h-12"></div>
	{:else if (list.data?.windows ?? []).length === 0}
		<Empty icon="calendar" title="No maintenance windows">{scope === 'upcoming' ? 'Nothing is in progress or scheduled.' : 'No windows recorded.'}</Empty>
	{:else}
		<ul class="card divide-y divide-line">
			{#each list.data?.windows ?? [] as w (w.id)}
				{@const st = STATE[w.state] ?? STATE.ended}
				<li class="flex flex-wrap items-center gap-3 px-pad py-3">
					<div class="min-w-0 flex-1">
						<p class="text-sm font-medium text-fg">
							{w.title}
							<span class="badge {st.cls}">{st.label}</span>
							{#if w.public}<span class="badge text-info">Public</span>{/if}
						</p>
						<p class="text-xs text-subtle">
							{formatDateTime(w.starts_at)} to {formatDateTime(w.ends_at)} ({formatDuration(w.ends_at - w.starts_at)}) · {windowServers(w, (id) => directory.name(id))}
						</p>
						{#if w.description}<p class="mt-0.5 text-sm text-muted">{w.description}</p>{/if}
					</div>
					{#if manage}
						<div class="flex gap-1">
							<button type="button" class="btn btn-ghost btn-sm" onclick={() => openEditor(w)}><Icon name="edit" size={14} /> Edit<span class="sr-only"> {w.title}</span></button>
							<button type="button" class="btn btn-ghost btn-sm" onclick={() => { delTarget = w; delError = null; delOpen = true; }}><Icon name="trash" size={14} /> Delete<span class="sr-only"> {w.title}</span></button>
						</div>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
</div>

<Dialog bind:open={editOpen} title={editing ? 'Edit maintenance window' : 'Schedule maintenance'} size="lg">
	<form id="mw-form" class="space-y-3" onsubmit={save}>
		<div>
			<label class="label" for="mw-title">Title</label>
			<input id="mw-title" class="input" bind:value={title} required maxlength="200" />
		</div>
		<div>
			<label class="label" for="mw-desc">Description (optional)</label>
			<textarea id="mw-desc" class="textarea font-sans text-sm" bind:value={description} maxlength="5000"></textarea>
		</div>
		<div class="grid gap-3 sm:grid-cols-2">
			<div>
				<label class="label" for="mw-start">Starts</label>
				<input id="mw-start" class="input" type="datetime-local" bind:value={starts} required />
			</div>
			<div>
				<label class="label" for="mw-end">Ends</label>
				<input id="mw-end" class="input" type="datetime-local" bind:value={ends} required />
			</div>
		</div>
		<p class="help">Times are in your browser's time zone. A window can last up to 31 days.</p>
		<label class="flex items-center gap-2 text-sm text-fg">
			<input type="checkbox" class="checkbox" bind:checked={everyServer} disabled={scoped} /> Applies to every server
		</label>
		{#if !everyServer}<ServerPicker bind:selected={servers} legend="Servers" />{/if}
		<label class="flex items-center gap-2 text-sm text-fg">
			<input type="checkbox" class="checkbox" bind:checked={isPublic} /> Show on the public status page
		</label>
		{#if saveError}<Notice kind="bad" title={saveError.message} hint={saveError.hint} />{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (editOpen = false)}>Cancel</button>
		<button type="submit" form="mw-form" class="btn btn-primary" disabled={saving}>{saving ? 'Saving…' : 'Save'}</button>
	{/snippet}
</Dialog>

<Dialog bind:open={delOpen} title="Delete maintenance window?" size="sm">
	<p class="text-sm text-muted">
		<span class="font-medium text-fg">{delTarget?.title}</span> will be deleted. If it already ran, uptime for that time is recalculated as normal monitored time.
	</p>
	{#if delError}<Notice kind="bad" class="mt-3" title={delError.message} hint={delError.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (delOpen = false)}>Cancel</button>
		<button type="button" class="btn btn-danger" onclick={remove} disabled={delBusy} data-autofocus>{delBusy ? 'Deleting…' : 'Delete window'}</button>
	{/snippet}
</Dialog>
