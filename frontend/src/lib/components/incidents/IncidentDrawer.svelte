<script lang="ts">
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { directory } from '../../directory.svelte.ts';
	import { formatDateTime, formatDuration, humanize } from '../../format.ts';
	import { can } from '../../session.svelte.ts';
	import { INCIDENT_SEVERITY, TONE_TEXT } from '../../ops.ts';
	import type { Incident, IncidentSeverity } from '../../ops-types.ts';
	import { toast } from '../../toast.svelte.ts';
	import Dialog from '../Dialog.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import ServerPicker from './ServerPicker.svelte';

	interface Props {
		open: boolean;
		incidentId: number | null;
		/** Called after any change so the list can refresh. */
		onchanged: () => void;
	}
	let { open = $bindable(), incidentId, onchanged }: Props = $props();
	const manage = can('incidents.manage');

	const inc = new Async<Incident>();
	function load() {
		if (incidentId === null) return;
		const id = incidentId;
		void inc.run((signal) => api.get<Incident>(`/api/v1/incidents/${id}`, { signal }), { keep: true });
	}
	$effect(() => {
		if (open && incidentId !== null) {
			editing = false;
			load();
		}
	});

	// ---------------------------------------------------------------- update form
	let body = $state('');
	let notePublic = $state(false);
	let posting = $state(false);
	let postError = $state<{ message: string; hint: string } | null>(null);

	async function post(action: 'note' | 'resolve' | 'reopen') {
		const cur = inc.data;
		if (!cur) return;
		posting = true;
		postError = null;
		try {
			inc.data = await api.post<Incident>(`/api/v1/incidents/${cur.id}/updates`, {
				body,
				public: notePublic,
				resolve: action === 'resolve',
				reopen: action === 'reopen'
			});
			body = '';
			notePublic = false;
			toast(action === 'resolve' ? 'Incident resolved.' : action === 'reopen' ? 'Incident reopened.' : 'Update added.');
			onchanged();
		} catch (err) {
			postError = errorText(err);
		} finally {
			posting = false;
		}
	}

	// ---------------------------------------------------------------- properties
	let editing = $state(false);
	let fTitle = $state('');
	let fSeverity = $state<IncidentSeverity>('major');
	let fPublic = $state(false);
	let fPublicTitle = $state('');
	let fServers = $state<number[]>([]);
	let saving = $state(false);
	let saveError = $state<{ message: string; hint: string } | null>(null);

	function startEdit() {
		const c = inc.data;
		if (!c) return;
		fTitle = c.title;
		fSeverity = c.severity;
		fPublic = c.public;
		fPublicTitle = c.public_title;
		fServers = [...(c.server_ids ?? [])];
		saveError = null;
		editing = true;
	}

	async function saveEdit(e: SubmitEvent) {
		e.preventDefault();
		const c = inc.data;
		if (!c) return;
		saving = true;
		saveError = null;
		try {
			inc.data = await api.patch<Incident>(`/api/v1/incidents/${c.id}`, {
				title: fTitle,
				severity: fSeverity,
				public: fPublic,
				public_title: fPublicTitle,
				server_ids: fServers
			});
			editing = false;
			toast('Incident saved.');
			onchanged();
		} catch (err) {
			saveError = errorText(err);
		} finally {
			saving = false;
		}
	}

	// ---------------------------------------------------------------- delete
	let delOpen = $state(false);
	let delBusy = $state(false);
	let delError = $state<{ message: string; hint: string } | null>(null);
	async function remove() {
		const c = inc.data;
		if (!c) return;
		delBusy = true;
		delError = null;
		try {
			await api.del(`/api/v1/incidents/${c.id}`, { query: { confirm: 'true' } });
			toast('Incident deleted.');
			delOpen = false;
			open = false;
			onchanged();
		} catch (err) {
			delError = errorText(err);
		} finally {
			delBusy = false;
		}
	}

	const KIND_LABEL: Record<string, string> = {
		opened: 'Opened',
		note: 'Update',
		resolved: 'Resolved',
		recovered: 'Recovered',
		reopened: 'Reopened'
	};
	function evidenceValue(v: unknown): string {
		if (v === null || v === undefined) return '—';
		if (typeof v === 'number' && v > 1e12) return formatDateTime(v);
		if (typeof v === 'object') return JSON.stringify(v);
		return String(v);
	}
</script>

<Dialog bind:open title={inc.data?.title ?? 'Incident'} variant="drawer">
	{#if inc.error}
		<ErrorState error={inc.error} what="this incident" onretry={load} />
	{:else if !inc.data}
		<div class="space-y-2"><div class="skeleton h-6"></div><div class="skeleton h-32"></div></div>
	{:else}
		{@const c = inc.data}
		{@const sev = INCIDENT_SEVERITY[c.severity] ?? INCIDENT_SEVERITY.major}
		<div class="space-y-5">
			<div class="flex flex-wrap items-center gap-1.5">
				<span class="badge {TONE_TEXT[sev.tone]}">{sev.label}</span>
				<span class="badge {c.status === 'open' ? 'text-bad' : 'text-ok'}">{c.status === 'open' ? 'Open' : 'Resolved'}</span>
				<span class="badge text-muted">{c.origin === 'automatic' ? 'Automatic' : 'Manual'}</span>
				{#if c.public}<span class="badge text-info">Public: {c.public_title || 'Service disruption'}</span>{:else}<span class="badge text-subtle">Internal</span>{/if}
				{#if c.reopen_count > 0}<span class="badge text-warn">Reopened {c.reopen_count}×</span>{/if}
			</div>

			<dl class="kv">
				<dt>Started</dt>
				<dd>{formatDateTime(c.started_at)}</dd>
				<dt>{c.resolved_at ? 'Resolved' : 'Duration so far'}</dt>
				<dd>{c.resolved_at ? `${formatDateTime(c.resolved_at)} · lasted ${formatDuration(c.duration_ms)}` : formatDuration(c.duration_ms)}</dd>
				<dt>Affected</dt>
				<dd>{(c.server_ids ?? []).length ? c.server_ids.map((id) => directory.name(id)).join(', ') : 'No specific server'}</dd>
				{#if c.origin === 'automatic'}
					<dt>Detected by</dt>
					<dd>{c.source === 'waywatch' ? 'Waywatch polling (observed from the Waywatch host)' : `${c.source}${c.region ? ` (${c.region})` : ''}`}</dd>
				{:else}
					<dt>Opened by</dt>
					<dd>{c.created_by || '—'}</dd>
				{/if}
			</dl>

			{#if manage}
				{#if editing}
					<form class="space-y-3 rounded-md border border-line p-3" onsubmit={saveEdit}>
						<div>
							<label class="label" for="inc-title">Internal title</label>
							<input id="inc-title" class="input" bind:value={fTitle} required maxlength="200" />
						</div>
						<div>
							<label class="label" for="inc-sev">Severity</label>
							<select id="inc-sev" class="select" bind:value={fSeverity}>
								<option value="minor">Minor</option><option value="major">Major</option><option value="critical">Critical</option>
							</select>
						</div>
						<ServerPicker bind:selected={fServers} legend="Affected servers" />
						<label class="flex items-center gap-2 text-sm text-fg">
							<input type="checkbox" class="checkbox" bind:checked={fPublic} /> Show on the public status page
						</label>
						{#if fPublic}
							<div>
								<label class="label" for="inc-ptitle">Public title</label>
								<input id="inc-ptitle" class="input" bind:value={fPublicTitle} maxlength="200" placeholder="Service disruption" />
								<p class="help">Only this title and updates you mark public are shown. Without a public title the page says "Service disruption".</p>
							</div>
						{/if}
						{#if saveError}<Notice kind="bad" title={saveError.message} hint={saveError.hint} />{/if}
						<div class="flex justify-end gap-2">
							<button type="button" class="btn btn-ghost btn-sm" onclick={() => (editing = false)}>Cancel</button>
							<button type="submit" class="btn btn-primary btn-sm" disabled={saving}>{saving ? 'Saving…' : 'Save'}</button>
						</div>
					</form>
				{:else}
					<div class="flex flex-wrap gap-2">
						<button type="button" class="btn btn-sm" onclick={startEdit}><Icon name="edit" size={14} /> Edit</button>
						<button type="button" class="btn btn-ghost btn-sm" onclick={() => { delError = null; delOpen = true; }}><Icon name="trash" size={14} /> Delete</button>
					</div>
				{/if}
			{/if}

			<section aria-labelledby="inc-timeline">
				<h3 id="inc-timeline" class="eyebrow mb-2">Timeline</h3>
				<ol class="space-y-3 border-l border-line pl-4">
					{#each c.updates ?? [] as u (u.id)}
						<li>
							<p class="text-sm">
								<span class="font-medium text-fg">{KIND_LABEL[u.kind] ?? humanize(u.kind)}</span>
								<span class="text-xs text-subtle">· {formatDateTime(u.ts)}{u.author ? ` · ${u.author}` : ''}</span>
								{#if u.public}<span class="badge ml-1 text-info">Public</span>{/if}
							</p>
							{#if u.body}<p class="mt-0.5 text-sm whitespace-pre-line text-muted">{u.body}</p>{/if}
							{#if u.evidence && Object.keys(u.evidence).length}
								<dl class="kv mt-1 rounded-md bg-sunken p-2 text-xs">
									{#each Object.entries(u.evidence) as [k, v] (k)}<dt>{humanize(k)}</dt><dd class="break-all">{evidenceValue(v)}</dd>{/each}
								</dl>
							{/if}
						</li>
					{/each}
				</ol>
			</section>

			{#if manage}
				<section aria-labelledby="inc-add" class="space-y-2">
					<h3 id="inc-add" class="eyebrow">Add an update</h3>
					<label class="sr-only" for="inc-body">Update</label>
					<textarea id="inc-body" class="textarea font-sans text-sm" bind:value={body} maxlength="5000" placeholder="What changed, what you found, what happens next"></textarea>
					<label class="flex items-center gap-2 text-sm text-fg">
						<input type="checkbox" class="checkbox" bind:checked={notePublic} disabled={!c.public} />
						Publish this update on the status page
					</label>
					{#if !c.public}<p class="help">Mark the incident public first to publish updates.</p>{/if}
					{#if postError}<Notice kind="bad" title={postError.message} hint={postError.hint} />{/if}
					<div class="flex flex-wrap justify-end gap-2">
						{#if c.status === 'open'}
							<button type="button" class="btn btn-sm" onclick={() => post('resolve')} disabled={posting}>Resolve</button>
						{:else}
							<button type="button" class="btn btn-sm" onclick={() => post('reopen')} disabled={posting}>Reopen</button>
						{/if}
						<button type="button" class="btn btn-primary btn-sm" onclick={() => post('note')} disabled={posting || !body.trim()}>Add update</button>
					</div>
				</section>
			{/if}
		</div>
	{/if}
</Dialog>

<Dialog bind:open={delOpen} title="Delete incident?" size="sm">
	<p class="text-sm text-muted">
		<span class="font-medium text-fg">{inc.data?.title}</span>, its timeline and evidence will be deleted. Uptime figures are not affected.
	</p>
	{#if delError}<Notice kind="bad" class="mt-3" title={delError.message} hint={delError.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (delOpen = false)}>Cancel</button>
		<button type="button" class="btn btn-danger" onclick={remove} disabled={delBusy} data-autofocus>{delBusy ? 'Deleting…' : 'Delete incident'}</button>
	{/snippet}
</Dialog>
