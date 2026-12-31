<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { onDestroy } from 'svelte';
	import { api, errorText } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { formatBytes, formatDateTime, formatNumber, plural, relativeTime } from '#lib/format.ts';
	import {
		isRunning,
		kindLabel,
		progressPercent,
		statusInfo,
		type Import,
		type SourcesResponse
	} from '#lib/imports.ts';
	import { can } from '#lib/session.svelte.ts';
	import { toast } from '#lib/toast.svelte.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ImportOptions from '#lib/components/imports/ImportOptions.svelte';
	import ImportReview from '#lib/components/imports/ImportReview.svelte';
	import ImportSchedules from '#lib/components/imports/ImportSchedules.svelte';
	import ImportStart from '#lib/components/imports/ImportStart.svelte';

	const allowed = $derived(can('history.import'));
	const currentId = $derived(Number(page.url.searchParams.get('id')) || null);
	const starting = $derived(page.url.searchParams.has('new'));

	const sources = new Async<SourcesResponse>();
	const list = new Async<Import[]>();
	const current = new Async<Import>();
	let reanalyze = $state(false);

	function loadList() {
		void list.run((signal) => api.get<{ items: Import[] }>('/api/v1/imports', { signal }).then((r) => r.items), { keep: true });
	}
	function loadCurrent(id: number) {
		void current.run((signal) => api.get<Import>(`/api/v1/imports/${id}`, { signal }), { keep: true });
	}

	$effect(() => {
		if (!allowed) return;
		void sources.run((signal) => api.get<SourcesResponse>('/api/v1/imports/sources', { signal }));
		loadList();
	});
	$effect(() => {
		reanalyze = false;
		if (allowed && currentId) loadCurrent(currentId);
		else current.data = null;
	});

	// Poll while a job runs.
	let timer: ReturnType<typeof setTimeout> | undefined;
	$effect(() => {
		const imp = current.data;
		clearTimeout(timer);
		if (imp && currentId === imp.id && isRunning(imp.status)) {
			timer = setTimeout(() => loadCurrent(imp.id), 1000);
		} else if (imp && !isRunning(imp.status)) {
			loadList();
		}
	});
	onDestroy(() => clearTimeout(timer));

	function open(id: number | null, extra = '') {
		const target = id ? `${resolve('history/import')}?id=${id}` : `${resolve('history/import')}${extra}`;
		void goto(target);
	}
	function started(imp: Import) {
		current.data = imp;
		reanalyze = false;
		if (currentId !== imp.id) open(imp.id);
		loadList();
	}

	const imp = $derived(current.data && current.data.id === currentId ? current.data : null);
	const source = $derived(sources.data?.sources.find((s) => s.kind === imp?.kind) ?? null);
	const pct = $derived(progressPercent(imp?.progress));

	// Cancel, roll back and delete.
	let busy = $state(false);
	let actionError = $state<{ message: string; hint: string } | null>(null);
	let confirm = $state<{ kind: 'rollback' | 'delete'; imp: Import } | null>(null);
	let confirmOpen = $state(false);

	async function cancelJob() {
		if (!imp) return;
		busy = true;
		try {
			await api.post(`/api/v1/imports/${imp.id}/cancel`);
			toast(imp.status === 'committing' ? 'Cancelling; the plays added so far are being removed.' : 'Analysis cancelled.', 'info');
			loadCurrent(imp.id);
		} catch (err) {
			toast(errorText(err).message, 'bad');
		} finally {
			busy = false;
		}
	}
	function ask(kind: 'rollback' | 'delete', target: Import) {
		actionError = null;
		confirm = { kind, imp: target };
		confirmOpen = true;
	}
	async function confirmAction() {
		if (!confirm) return;
		const { kind, imp: target } = confirm;
		busy = true;
		actionError = null;
		try {
			if (kind === 'rollback') {
				const next = await api.post<Import>(`/api/v1/imports/${target.id}/rollback`, { confirm: true });
				toast('Rolling back the import.', 'info');
				if (currentId === target.id) current.data = next;
				else open(target.id);
			} else {
				await api.del(`/api/v1/imports/${target.id}`);
				toast('Import discarded.');
				if (currentId === target.id) open(null);
			}
			confirmOpen = false;
			loadList();
		} catch (err) {
			actionError = errorText(err);
		} finally {
			busy = false;
		}
	}
	function sourceText(i: Import): string {
		return i.kind === 'server_pull' ? (i.source_server_name || 'Deleted server') : i.file_name;
	}
</script>

<PageHeader title="Import history" description="Bring in plays recorded before Waywatch, or move history between Waywatch instances.">
	{#snippet actions()}
		<a class="btn btn-sm" href={resolve('history')}><Icon name="chevron-left" size={14} /> History</a>
		{#if allowed && (currentId || starting)}
			<a class="btn btn-sm" href={resolve('history/import')}>All imports</a>
		{/if}
		{#if allowed && (currentId || !starting)}
			<button type="button" class="btn btn-sm btn-primary" onclick={() => open(null, '?new')}><Icon name="plus" size={14} /> New import</button>
		{/if}
	{/snippet}
</PageHeader>

{#if !allowed}
	<Notice kind="info" title="Not available">Importing history requires the history.import permission.</Notice>
{:else if sources.error}
	<ErrorState error={sources.error} what="import sources" />
{:else if currentId}
	{#if current.error && !imp}
		<ErrorState error={current.error} what="this import" onretry={() => loadCurrent(currentId)} />
	{:else if !imp || !sources.data}
		<div class="card card-pad space-y-2" role="status" aria-label="Loading import"><div class="skeleton h-16"></div><div class="skeleton h-32"></div></div>
	{:else if isRunning(imp.status)}
		<section class="card card-pad" aria-labelledby="imp-run-h" aria-busy="true">
			<h2 id="imp-run-h" class="text-base font-semibold text-fg">
				{imp.status === 'analyzing' ? 'Analyzing' : imp.status === 'committing' ? 'Importing plays' : 'Rolling back'} · {sourceText(imp)}
			</h2>
			<div class="mt-3 max-w-xl">
				{#if pct !== null}
					<progress class="h-2 w-full" max="100" value={pct} aria-label="Progress"></progress>
					<p class="num mt-1 text-sm text-muted">
						{pct}% · {imp.progress?.unit === 'bytes' ? `${formatBytes(imp.progress.done)} of ${formatBytes(imp.progress.total)}` : `${formatNumber(imp.progress?.done ?? 0)} of ${plural(imp.progress?.total ?? 0, 'play')}`}
					</p>
				{:else}
					<progress class="h-2 w-full" aria-label="Progress"></progress>
					<p class="num mt-1 text-sm text-muted">{imp.progress ? `${formatNumber(imp.progress.done)} rows read` : 'Starting…'}</p>
				{/if}
			</div>
			<p class="mt-3 text-sm text-muted">
				{#if imp.status === 'committing'}
					Plays are written in batches. Cancelling, or a restart of Waywatch, removes every play this import added.
				{:else if imp.status === 'rolling_back'}
					Every play this import created is being deleted. A rollback cannot be cancelled.
				{:else}
					You can leave this page; the job continues in the background.
				{/if}
			</p>
			{#if imp.status !== 'rolling_back'}
				<button type="button" class="btn mt-3" disabled={busy} onclick={cancelJob}><Icon name="stop" size={14} /> Cancel</button>
			{/if}
		</section>
	{:else if (imp.status === 'uploaded' || imp.status === 'failed' || reanalyze) && imp.status !== 'committed'}
		<ImportOptions {imp} {source} fields={sources.data.csv_fields} onstarted={started} />
		{#if reanalyze}
			<button type="button" class="btn btn-ghost mt-3" onclick={() => (reanalyze = false)}>Back to the review</button>
		{/if}
	{:else if imp.status === 'ready'}
		{#if imp.message}<Notice kind="warn" class="mb-gutter">{imp.message}</Notice>{/if}
		<ImportReview {imp} onstarted={started} onreanalyze={() => (reanalyze = true)} />
	{:else}
		{@const st = statusInfo(imp.status)}
		{@const r = imp.summary.result}
		<section class="card card-pad" aria-labelledby="imp-done-h">
			<h2 id="imp-done-h" class="text-base font-semibold text-fg"><span class={st.cls}>{st.label}</span> · {sourceText(imp)}</h2>
			{#if imp.message}<Notice kind="info" class="mt-3">{imp.message}</Notice>{/if}
			{#if r}
				<dl class="kv mt-4">
					<dt>Imported</dt><dd class="num">{formatNumber(r.imported)}</dd>
					<dt>Already imported before</dt><dd class="num">{formatNumber(r.existing_duplicates)}</dd>
					<dt>Probable duplicates skipped</dt><dd class="num">{formatNumber(r.probable_duplicates)}</dd>
					<dt>Skipped (users)</dt><dd class="num">{formatNumber(r.skipped_users)}</dd>
					<dt>Skipped (servers)</dt><dd class="num">{formatNumber(r.skipped_servers)}</dd>
					<dt>Users added</dt><dd class="num">{formatNumber(r.users_created)}</dd>
					{#if r.rolled_back}<dt>Removed by rollback</dt><dd class="num">{formatNumber(r.rolled_back)}</dd>{/if}
					{#if imp.committed_at}<dt>Imported at</dt><dd>{formatDateTime(imp.committed_at)}</dd>{/if}
					{#if imp.rolled_back_at}<dt>Rolled back at</dt><dd>{formatDateTime(imp.rolled_back_at)}</dd>{/if}
				</dl>
			{/if}
			{#if imp.status === 'committed'}
				<p class="mt-3 text-sm text-muted">
					Imported plays show an “Imported” badge in History. Users added by the import stay after a rollback; remove them from
					the media server if they are not needed.
				</p>
			{/if}
			<div class="mt-4 flex flex-wrap gap-2">
				{#if imp.status === 'committed'}
					<a class="btn" href={resolve('history')}>Open history</a>
					<button type="button" class="btn btn-ghost text-bad" onclick={() => ask('rollback', imp)}><Icon name="trash" size={14} /> Roll back…</button>
				{:else if imp.status === 'rolled_back' || imp.status === 'expired'}
					<button type="button" class="btn btn-ghost" onclick={() => ask('delete', imp)}><Icon name="trash" size={14} /> Remove from the list…</button>
				{/if}
			</div>
		</section>
	{/if}
{:else if starting && sources.data}
	<ImportStart sources={sources.data} initialSource={page.url.searchParams.get('source')} oncreated={started} />
{:else if !starting}
	<section class="card" aria-labelledby="imp-list-h">
		<h2 id="imp-list-h" class="sr-only">Imports</h2>
		{#if list.error}
			<div class="p-pad"><ErrorState error={list.error} what="imports" onretry={loadList} /></div>
		{:else if !list.data}
			<div class="space-y-2 p-pad" role="status" aria-label="Loading imports">{#each [0, 1, 2] as i (i)}<div class="skeleton h-10"></div>{/each}</div>
		{:else if list.data.length === 0}
			<Empty icon="history" title="No imports yet">
				Import plays from the Playback Reporting plugin, a Jellystat backup, a Waywatch export or a CSV file.
				{#snippet action()}
					<button type="button" class="btn btn-primary btn-sm" onclick={() => open(null, '?new')}><Icon name="plus" size={14} /> New import</button>
				{/snippet}
			</Empty>
		{:else}
			<div class="overflow-x-auto">
				<table class="table">
					<thead>
						<tr>
							<th scope="col">Started</th>
							<th scope="col">Source</th>
							<th scope="col">Status</th>
							<th scope="col" class="text-right">Plays</th>
							<th scope="col">By</th>
							<th scope="col"><span class="sr-only">Actions</span></th>
						</tr>
					</thead>
					<tbody>
						{#each list.data as i (i.id)}
							{@const st = statusInfo(i.status)}
							<tr>
								<td class="num whitespace-nowrap text-muted" title={formatDateTime(i.created_at)}>{relativeTime(i.created_at, clock.now)}</td>
								<td class="max-w-[22rem]">
									<a class="link block truncate font-medium" href="{resolve('history/import')}?id={i.id}">{sourceText(i)}</a>
									<span class="block text-xs text-muted">{kindLabel(i.kind)}</span>
								</td>
								<td class="whitespace-nowrap"><span class="text-sm {st.cls}">{st.label}</span></td>
								<td class="num text-right whitespace-nowrap">
									{#if i.summary.result}{formatNumber(i.summary.result.imported)} imported{:else if i.summary.staged}{plural(i.summary.staged, 'play')} ready{:else}—{/if}
								</td>
								<td class="whitespace-nowrap text-muted">{i.created_by}</td>
								<td class="text-right whitespace-nowrap">
									{#if i.status === 'committed'}
										<button type="button" class="btn btn-ghost btn-sm text-bad" onclick={() => ask('rollback', i)}>Roll back…</button>
									{:else if !isRunning(i.status)}
										<button type="button" class="btn btn-ghost btn-sm" onclick={() => ask('delete', i)}>{i.status === 'rolled_back' || i.status === 'expired' ? 'Remove…' : 'Discard…'}</button>
									{/if}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</section>
	{#if sources.data}<ImportSchedules servers={sources.data.servers} />{/if}
{/if}

<Dialog bind:open={confirmOpen} title={confirm?.kind === 'rollback' ? 'Roll back this import?' : 'Remove this import?'} size="sm" initialFocus="[data-autofocus]">
	{#if confirm?.kind === 'rollback'}
		<p class="text-sm text-muted">
			Every play this import created ({formatNumber(confirm.imp.summary.result?.imported ?? 0)}) is deleted from history and
			statistics. Plays recorded live and other imports are not touched. The import stays in the list, marked as rolled back.
		</p>
	{:else if confirm}
		<p class="text-sm text-muted">
			{confirm.imp.status === 'rolled_back' || confirm.imp.status === 'expired'
				? 'The record of this import is removed from the list. Your history is not changed.'
				: 'The uploaded file and the analysis are discarded. Nothing was imported, so your history is not changed.'}
		</p>
	{/if}
	{#if actionError}<Notice kind="bad" class="mt-3" title={actionError.message} hint={actionError.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" data-autofocus onclick={() => (confirmOpen = false)}>Cancel</button>
		<button type="button" class="btn btn-danger" disabled={busy} onclick={confirmAction}>
			{busy ? 'Working…' : confirm?.kind === 'rollback' ? 'Roll back' : 'Remove'}
		</button>
	{/snippet}
</Dialog>
