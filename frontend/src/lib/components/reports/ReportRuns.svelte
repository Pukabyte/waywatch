<script lang="ts">
	// Run history for one report, newest first, with per-run downloads.
	import { api, errorText } from '../../api.ts';
	import { formatDateTime, humanize } from '../../format.ts';
	import { notifyData } from '../../notify-data.svelte.ts';
	import {
		downloadUrl,
		formatPeriod,
		formatRunDuration,
		RUN_STATUS,
		runStatusLabel,
		runTriggerLabel,
		type Report,
		type ReportRun
	} from '../../reports.ts';
	import Dialog from '../Dialog.svelte';
	import Empty from '../Empty.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon, { type IconName } from '../Icon.svelte';
	import DeliveryStatusBadge from '../notifications/DeliveryStatusBadge.svelte';

	let { open = $bindable(), report }: { open: boolean; report: Report | null } = $props();

	const PAGE = 20;
	let runs = $state<ReportRun[]>([]);
	let loaded = $state(false);
	let error = $state<unknown>(null);
	let loading = $state(false);
	let more = $state(false);
	let ctrl: AbortController | null = null;

	const tones: Record<string, { cls: string; icon: IconName }> = {
		ok: { cls: 'text-ok', icon: 'check-circle' },
		warn: { cls: 'text-warn', icon: 'alert' },
		bad: { cls: 'text-bad', icon: 'x-circle' },
		info: { cls: 'text-info', icon: 'history' },
		muted: { cls: 'text-subtle', icon: 'eye-off' }
	};
	function runMeta(r: ReportRun): string {
		const parts = [runTriggerLabel(r), `started ${formatDateTime(r.started_at)}`];
		if (r.duration_ms != null) parts.push(`took ${formatRunDuration(r.duration_ms)}`);
		parts.push(r.timezone);
		return parts.join(' · ');
	}

	function tone(status: string) {
		return tones[RUN_STATUS[status as keyof typeof RUN_STATUS]?.tone ?? 'muted'];
	}

	async function load(reset: boolean) {
		if (!report) return;
		ctrl?.abort();
		const c = new AbortController();
		ctrl = c;
		loading = true;
		try {
			const before = reset ? undefined : runs.at(-1)?.id;
			const res = await api.get<{ runs: ReportRun[] }>(`/api/v1/reports/${report.id}/runs`, {
				query: { limit: PAGE, before },
				signal: c.signal
			});
			runs = reset ? res.runs : [...runs, ...res.runs];
			more = res.runs.length === PAGE;
			error = null;
			loaded = true;
		} catch (err) {
			if (c.signal.aborted) return;
			error = err;
		} finally {
			if (ctrl === c) loading = false;
		}
	}

	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			runs = [];
			loaded = false;
			error = null;
			void load(true);
		}
		if (!open && wasOpen) ctrl?.abort();
		wasOpen = open;
	});
</script>

<Dialog
	bind:open
	variant="drawer"
	title={report ? `History of “${report.name}”` : 'History'}
	description="The last 100 runs are kept, for up to 180 days."
>
	{#if error && !loaded}
		<ErrorState {error} what="run history" onretry={() => load(true)} />
	{:else if !loaded}
		<div class="space-y-2"><div class="skeleton h-16"></div><div class="skeleton h-16"></div></div>
	{:else if runs.length === 0}
		<Empty icon="history" title="No runs yet">
			Runs appear here after the report is sent on schedule or with Send now.
		</Empty>
	{:else}
		<p class="mb-3 text-xs text-subtle">
			Downloads rebuild a run’s period from the data Waywatch has now, so they can differ from what was sent if history
			was deleted or imported since.
		</p>
		<ol class="space-y-3">
			{#each runs as r (r.id)}
				{@const t = tone(r.status)}
				<li class="rounded-md border border-line p-3">
					<div class="flex flex-wrap items-start justify-between gap-2">
						<div class="min-w-0">
							<p class="flex flex-wrap items-center gap-2 text-sm font-medium text-fg">
								<span class="badge {t.cls}"><Icon name={t.icon} size={12} />{runStatusLabel(r.status)}</span>
								{formatPeriod(r.range_from, r.range_to, r.timezone)}
							</p>
							<p class="mt-0.5 text-xs text-muted">{runMeta(r)}</p>
						</div>
						{#if r.status !== 'running'}
							<div class="flex flex-wrap gap-1" role="group" aria-label="Download run {r.id}">
								{#each ['html', 'csv', 'json'] as const as f (f)}
									<a class="btn btn-ghost btn-sm" href={downloadUrl(r.report_id, f, r.id)} download>
										<Icon name="download" size={14} />{f.toUpperCase()}
									</a>
								{/each}
							</div>
						{/if}
					</div>
					{#if r.error}
						<p class="mt-2 text-sm break-words {r.status === 'skipped' ? 'text-muted' : 'text-bad'}">{r.error}</p>
					{/if}
					{#if r.deliveries.length}
						<ul class="mt-2 space-y-1 border-t border-line pt-2">
							{#each r.deliveries as d (d.channel_id)}
								<li class="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs">
									<DeliveryStatusBadge status={d.status} />
									<span class="font-medium text-fg">{d.channel_name || `Channel ${d.channel_id}`}</span>
									<span class="text-subtle">{notifyData.kind(d.channel_kind)?.name ?? humanize(d.channel_kind)}</span>
									{#if d.attempts > 1}<span class="text-subtle">{d.attempts} attempts</span>{/if}
									{#if d.error}<span class="basis-full break-words text-muted">{d.error}</span>{/if}
								</li>
							{/each}
						</ul>
					{/if}
				</li>
			{/each}
		</ol>
		{#if error}
			<p class="mt-3 text-sm text-bad" role="alert">{errorText(error).message}</p>
		{/if}
		{#if more}
			<div class="mt-3 flex justify-center">
				<button type="button" class="btn btn-sm" onclick={() => load(false)} disabled={loading}>
					{loading ? 'Loading…' : 'Load older runs'}
				</button>
			</div>
		{/if}
	{/if}
</Dialog>
