<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { api, errorText } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { directory } from '#lib/directory.svelte.ts';
	import { formatDateTime, humanize, relativeTime } from '#lib/format.ts';
	import { can, session } from '#lib/session.svelte.ts';
	import { notifyData } from '#lib/notify-data.svelte.ts';
	import {
		buildReportInput,
		describeSchedule,
		downloadUrl,
		rangePhrase,
		reportFormFrom,
		RUN_STATUS,
		runStatusLabel,
		sendSummary,
		type Catalog,
		type ChannelRef,
		type PreviewResult,
		type Report,
		type ReportRun
	} from '#lib/reports.ts';
	import { toast } from '#lib/toast.svelte.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Switch from '#lib/components/notifications/Switch.svelte';
	import ReportEditor from '#lib/components/reports/ReportEditor.svelte';
	import ReportPreview from '#lib/components/reports/ReportPreview.svelte';
	import ReportRuns from '#lib/components/reports/ReportRuns.svelte';

	const allowed = $derived(can('reports.view'));
	const manage = $derived.by(() => {
		if (!can('reports.manage')) {
			return { allowed: false, reason: 'You can view reports, previews and downloads. Changing or sending them requires the reports.manage permission.' };
		}
		if (session.principal?.server_scope != null) {
			return {
				allowed: false,
				reason: 'Your account is restricted to specific servers, so it cannot change or send reports, which are delivered to shared notification channels.'
			};
		}
		return { allowed: true, reason: '' };
	});

	const list = new Async<Report[]>();
	const catalog = new Async<Catalog>();
	const channels = new Async<ChannelRef[]>();

	function loadReports() {
		return list.run((signal) => api.get<{ reports: Report[] }>('/api/v1/reports', { signal }).then((r) => r.reports), {
			keep: true
		});
	}
	function loadCatalog() {
		if (!catalog.data) void catalog.run((signal) => api.get<Catalog>('/api/v1/reports/sections', { signal }));
	}
	function loadChannels() {
		void channels.run((signal) =>
			api.get<{ channels: ChannelRef[] }>('/api/v1/reports/channels', { signal }).then((r) => r.channels)
		);
	}

	onMount(() => {
		if (!can('reports.view')) return;
		void loadReports();
		loadCatalog();
		if (can('notifications.view')) notifyData.loadCatalogs();
	});

	const TONE_CLASS = { ok: 'text-ok', warn: 'text-warn', bad: 'text-bad', info: 'text-info', muted: 'text-muted' };
	const reports = $derived(list.data ?? []);
	const maxReports = $derived(catalog.data?.limits.max_reports ?? 50);

	function serversText(r: Report): string {
		if (r.server_ids === null) return 'All servers';
		return r.server_ids.map((id) => directory.name(id)).join(', ');
	}

	function sectionNames(r: Report): string {
		const names = new Map((catalog.data?.sections ?? []).map((s) => [s.id, s.name]));
		return r.sections.map((s) => names.get(s) ?? humanize(s)).join(', ');
	}

	// ------------------------------------------------ edit / create
	let editOpen = $state(false);
	let editing = $state<Report | null>(null);
	let preset = $state<'newsletter' | null>(null);
	function openEditor(r: Report | null, p: 'newsletter' | null = null) {
		preset = p;
		loadCatalog();
		loadChannels();
		editing = r;
		editOpen = true;
	}

	// ------------------------------------------------ schedule toggle
	let toggling = $state<Record<number, boolean>>({});
	async function toggle(r: Report, enabled: boolean) {
		const { input } = buildReportInput({ ...reportFormFrom(r), enabled });
		toggling[r.id] = true;
		try {
			await api.patch(`/api/v1/reports/${r.id}`, input);
			toast(`Report “${r.name}” ${enabled ? 'scheduled' : 'unscheduled'}.`);
			await loadReports();
		} catch (err) {
			toast(errorText(err).message, 'bad');
		} finally {
			toggling[r.id] = false;
		}
	}

	// ------------------------------------------------ send now
	let sending = $state<Record<number, boolean>>({});
	async function sendNow(r: Report) {
		sending[r.id] = true;
		try {
			const run = await api.post<ReportRun>(`/api/v1/reports/${r.id}/send`);
			const s = sendSummary(run);
			toast(s.text, s.kind, s.kind === 'ok' ? 4500 : 8000);
			await loadReports();
		} catch (err) {
			toast(errorText(err).message, 'bad', 8000);
		} finally {
			sending[r.id] = false;
		}
	}

	// ------------------------------------------------ preview
	let previewOpen = $state(false);
	let previewing = $state<Report | null>(null);
	const preview = new Async<PreviewResult>();
	function openPreview(r: Report) {
		previewing = r;
		previewOpen = true;
		const { input } = buildReportInput(reportFormFrom(r), { preview: true });
		input.name = r.name;
		void preview.run((signal) => api.post<PreviewResult>('/api/v1/reports/preview', input, { signal }));
	}
	$effect(() => {
		if (!previewOpen) preview.abort();
	});

	// ------------------------------------------------ history
	let runsOpen = $state(false);
	let runsFor = $state<Report | null>(null);

	// ------------------------------------------------ delete
	let deleting = $state<Report | null>(null);
	let deleteOpen = $state(false);
	let deleteBusy = $state(false);
	let deleteError = $state<{ message: string; hint: string } | null>(null);
	async function remove() {
		if (!deleting) return;
		deleteBusy = true;
		deleteError = null;
		try {
			await api.del(`/api/v1/reports/${deleting.id}`);
			toast(`Report “${deleting.name}” deleted.`);
			deleteOpen = false;
			await loadReports();
			await tick();
			if (document.activeElement === document.body) document.querySelector<HTMLElement>('[data-new-report]')?.focus();
		} catch (err) {
			deleteError = errorText(err);
		} finally {
			deleteBusy = false;
		}
	}
</script>

<PageHeader
	title="Reports"
	description="Daily, weekly or monthly summaries of playback, quality and server health, sent to your notification channels or downloaded as HTML, CSV or JSON."
>
	{#snippet actions()}
		{#if allowed && manage.allowed}
			<button
				type="button"
				class="btn"
				onclick={() => openEditor(null, 'newsletter')}
				disabled={reports.length >= maxReports}
				title="A weekly list of newly added movies and shows, with posters, for email or chat"
			>
				<Icon name="send" size={16} /> New newsletter
			</button>
			<button
				type="button"
				class="btn btn-primary"
				onclick={() => openEditor(null)}
				disabled={reports.length >= maxReports}
				title={reports.length >= maxReports ? `At most ${maxReports} reports` : undefined}
				data-new-report
			>
				<Icon name="plus" size={16} /> New report
			</button>
		{/if}
	{/snippet}
</PageHeader>

{#if !allowed}
	<Empty icon="lock" title="No permission">Viewing reports requires the reports.view permission.</Empty>
{:else}
	{#if !manage.allowed}
		<Notice kind="info" class="mb-gutter" title="Read only">{manage.reason}</Notice>
	{/if}

	{#if list.error && !list.data}
		<ErrorState error={list.error} what="reports" onretry={() => loadReports()} />
	{:else if !list.data}
		<div class="space-y-3"><div class="skeleton h-28"></div><div class="skeleton h-28"></div></div>
	{:else if reports.length === 0}
		<div class="card">
			<Empty icon="report" title="No reports yet">
				{#if manage.allowed}
					Create a report to get a regular summary in your inbox or chat, or to download one on demand.
				{:else}
					No reports are visible to your account.
				{/if}
			</Empty>
		</div>
	{:else}
		<ul class="space-y-3" aria-label="Reports">
			{#each reports as r (r.id)}
				{@const last = r.last_run}
				<li class="card card-pad">
					<div class="flex flex-wrap items-start justify-between gap-3">
						<div class="min-w-0 flex-1">
							<h2 class="text-sm font-semibold break-words text-fg">{r.name}</h2>
							<p class="mt-0.5 text-xs text-muted">
								{describeSchedule(r.schedule)} · covers {rangePhrase(r.range)} · {serversText(r)}
							</p>
						</div>
						<div class="flex items-center gap-2">
							{#if manage.allowed}
								<Switch
									checked={r.enabled}
									label="Send report {r.name} on schedule"
									busy={!!toggling[r.id]}
									onchange={(v) => toggle(r, v)}
								/>
							{:else}
								<span class="text-xs {r.enabled ? 'text-fg' : 'text-subtle'}">{r.enabled ? 'Scheduled' : 'Not scheduled'}</span>
							{/if}
						</div>
					</div>

					<dl class="mt-3 grid gap-x-6 gap-y-2 text-xs sm:grid-cols-2 lg:grid-cols-4">
						<div class="min-w-0">
							<dt class="text-subtle">Sections</dt>
							<dd class="text-muted">{sectionNames(r)}</dd>
						</div>
						<div class="min-w-0">
							<dt class="text-subtle">Sent to</dt>
							<dd class="flex flex-wrap gap-1">
								{#each r.channels as c (c.id)}
									<span class="badge text-muted">{c.name}{c.enabled ? '' : ' (disabled)'}</span>
								{:else}
									<span class="text-warn">No channels</span>
								{/each}
							</dd>
						</div>
						<div>
							<dt class="text-subtle">Next run</dt>
							<dd class="text-muted">
								{#if r.enabled && r.next_run_at}
									<time datetime={new Date(r.next_run_at).toISOString()}>{formatDateTime(r.next_run_at)}</time>
								{:else}
									—
								{/if}
							</dd>
						</div>
						<div>
							<dt class="text-subtle">Last run</dt>
							<dd class="text-muted">
								{#if last}
									<span class="font-medium {TONE_CLASS[RUN_STATUS[last.status]?.tone ?? 'muted']}">{runStatusLabel(last.status)}</span>
									{relativeTime(last.started_at)}
								{:else}
									Never
								{/if}
							</dd>
						</div>
					</dl>

					<div class="mt-3 flex flex-wrap items-center gap-1 border-t border-line pt-3">
						<button type="button" class="btn btn-ghost btn-sm" onclick={() => openPreview(r)}>
							<Icon name="eye" size={14} /> Preview<span class="sr-only"> {r.name}</span>
						</button>
						<button
							type="button"
							class="btn btn-ghost btn-sm"
							onclick={() => {
								runsFor = r;
								runsOpen = true;
							}}
						>
							<Icon name="history" size={14} /> History<span class="sr-only"> of {r.name}</span>
						</button>
						<span class="mx-1 h-4 w-px bg-line" aria-hidden="true"></span>
						<span class="text-xs text-subtle" id="dl-{r.id}">Download</span>
						{#each ['html', 'csv', 'json'] as const as f (f)}
							<a class="btn btn-ghost btn-sm" href={downloadUrl(r.id, f)} download aria-describedby="dl-{r.id}">
								<Icon name="download" size={14} />{f.toUpperCase()}<span class="sr-only"> of {r.name}</span>
							</a>
						{/each}
						{#if manage.allowed}
							<span class="ml-auto flex flex-wrap gap-1">
								<button
									type="button"
									class="btn btn-sm"
									onclick={() => sendNow(r)}
									disabled={!!sending[r.id] || r.channel_ids.length === 0}
									title={r.channel_ids.length === 0 ? 'Add a channel first' : undefined}
								>
									<Icon name="send" size={14} />
									{sending[r.id] ? 'Sending…' : 'Send now'}<span class="sr-only"> {r.name}</span>
								</button>
								<button type="button" class="btn btn-ghost btn-sm" onclick={() => openEditor(r)}>
									<Icon name="edit" size={14} /> Edit<span class="sr-only"> {r.name}</span>
								</button>
								<button
									type="button"
									class="btn btn-ghost btn-sm"
									onclick={() => {
										deleting = r;
										deleteError = null;
										deleteOpen = true;
									}}
								>
									<Icon name="trash" size={14} /> Delete<span class="sr-only"> {r.name}</span>
								</button>
							</span>
						{/if}
					</div>
				</li>
			{/each}
		</ul>
		<p class="mt-3 text-xs text-subtle">
			Downloads cover the period the report would cover if it ran now. Use History for earlier periods.
		</p>
	{/if}

	<Dialog bind:open={previewOpen} title={previewing ? `Preview of “${previewing.name}”` : 'Preview'} size="lg">
		{#if preview.error}
			<ErrorState error={preview.error} what="the preview" onretry={() => previewing && openPreview(previewing)} />
		{:else if !preview.data || preview.loading}
			<div class="space-y-2"><div class="skeleton h-10"></div><div class="skeleton h-64"></div></div>
		{:else}
			<ReportPreview preview={preview.data} />
		{/if}
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (previewOpen = false)}>Close</button>
		{/snippet}
	</Dialog>

	<ReportRuns bind:open={runsOpen} report={runsFor} />

	{#if manage.allowed}
		<ReportEditor
			bind:open={editOpen}
			report={editing}
			{preset}
			catalog={catalog.data}
			catalogError={catalog.error}
			channels={channels.data}
			channelsError={channels.error}
			onsaved={() => void loadReports()}
		/>

		<Dialog bind:open={deleteOpen} title="Delete report?" size="sm">
			<p class="text-sm text-muted">
				“{deleting?.name}” stops being sent and its run history is deleted. Messages already delivered are not affected.
			</p>
			{#if deleteError}<Notice kind="bad" class="mt-3" title={deleteError.message} hint={deleteError.hint} />{/if}
			{#snippet footer()}
				<button type="button" class="btn btn-ghost" onclick={() => (deleteOpen = false)}>Cancel</button>
				<button type="button" class="btn btn-danger" onclick={remove} disabled={deleteBusy} data-autofocus>
					{deleteBusy ? 'Deleting…' : 'Delete report'}
				</button>
			{/snippet}
		</Dialog>
	{/if}
{/if}
