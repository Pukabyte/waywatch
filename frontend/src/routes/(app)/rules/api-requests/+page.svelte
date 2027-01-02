<script lang="ts">
	// Settings and live state of the API request alert whose numbers come from
	// an external collector (docs/api-request-monitor.md).
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, errorText } from '#lib/api.ts';
	import { monitorHealth, type ManagedMonitor, type MonitorConfig } from '#lib/api-monitor.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { directory } from '#lib/directory.svelte.ts';
	import { formatDateTime, formatNumber, plural, relativeTime, toMs } from '#lib/format.ts';
	import { can, session } from '#lib/session.svelte.ts';
	import { toast } from '#lib/toast.svelte.ts';
	import Empty from '#lib/components/Empty.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Section from '#lib/components/settings/Section.svelte';

	const PATH = '/api/v1/api-monitors/account';
	const THRESHOLDS = [
		{ key: '5m', label: 'API requests in 5 minutes' },
		{ key: '1h', label: 'API requests in 1 hour' },
		{ key: '24h', label: 'API requests in 24 hours' },
		{ key: 'preview_5m', label: 'Collection previews in 5 minutes' }
	];

	const allowed = $derived(can('rules.view'));
	const manage = $derived(can('rules.manage') && session.principal?.server_scope == null);

	const monitor = new Async<ManagedMonitor>();
	const m = $derived(monitor.data);
	const status = $derived(m?.status);
	const health = $derived(m ? monitorHealth(m, clock.now) : null);
	const incident = $derived(status?.incident_id ?? status?.active_incident_id);
	const lastSuccess = $derived(status?.last_successful_utc || (status?.collector_healthy ? status.checked_utc : ''));

	// The form is filled once, by the first answer that has settings, so a
	// refresh never overwrites what someone is typing.
	let form = $state<MonitorConfig | null>(null);
	async function load() {
		await monitor.run((signal) => api.get<ManagedMonitor>(PATH, { signal }), { keep: true });
		if (!form && monitor.data?.config) form = $state.snapshot(monitor.data.config);
	}
	onMount(() => {
		if (!allowed) return;
		void load();
		const timer = setInterval(() => {
			if (!busy) void load();
		}, 30_000);
		return () => {
			clearInterval(timer);
			monitor.abort();
		};
	});

	let busy = $state(false);
	let saveError = $state<{ message: string; hint: string } | null>(null);
	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (!form) return;
		busy = true;
		saveError = null;
		// An answer still on its way would show the old settings again.
		monitor.abort();
		try {
			const saved = await api.patch<ManagedMonitor>(PATH, form);
			monitor.data = saved;
			if (saved.config) form = $state.snapshot(saved.config);
			toast('Alert settings saved. The collector uses them from its next check.');
		} catch (err) {
			saveError = errorText(err);
		} finally {
			busy = false;
		}
	}

	function when(t: string | undefined): string {
		return toMs(t) === null ? 'Not reported' : `${formatDateTime(t)} (${relativeTime(t, clock.now)})`;
	}
</script>

<PageHeader title="API request alerts" description="Alerts on how many API requests one account makes, counted by an external collector.">
	{#snippet actions()}
		<a class="btn btn-sm" href={resolve('rules')}><Icon name="chevron-left" size={14} /> Rules</a>
	{/snippet}
</PageHeader>

{#if !allowed}
	<Empty icon="lock" title="No permission">Viewing API request alerts requires the rules.view permission.</Empty>
{:else if !m}
	{#if monitor.error}
		<ErrorState error={monitor.error} what="the API request monitor" onretry={load} />
	{:else}
		<div class="space-y-gutter" aria-hidden="true"><div class="skeleton h-40"></div><div class="skeleton h-72"></div></div>
	{/if}
{:else if !m.available}
	<div class="card">
		<Empty icon="zap" title="No collector is set up">
			These alerts need an external program that counts the requests of an account. docs/api-request-monitor.md describes the
			files it shares with Waywatch.
		</Empty>
	</div>
{:else}
	<div class="space-y-gutter">
		{#if monitor.error}
			<Notice kind="warn" title="Could not refresh">{errorText(monitor.error).message} The values below are from the last answer.</Notice>
		{/if}
		{#if m.problem}
			<Notice kind="bad" title="The collector's files cannot be used" hint="Correct the file in the folder set by WAYWATCH_API_MONITOR_DIR. Settings cannot be changed here until then.">
				{m.problem}
			</Notice>
		{/if}

		{#if m.username}
			<Section
				title={m.username}
				description="Account {m.account_id} on {directory.name(m.server_id)}{m.service_id ? ` · service #${m.service_id}` : ''}"
			>
				{#snippet actions()}
					<span class="badge {health?.tone}" data-collector-health>{health?.label}</span>
				{/snippet}
				<dl class="grid gap-4 text-sm sm:grid-cols-2 lg:grid-cols-4">
					{#each THRESHOLDS as t (t.key)}
						<div>
							<dt class="text-xs text-muted">{t.label}</dt>
							<dd class="mt-0.5 text-lg font-semibold text-fg tabular-nums">
								{status?.counts?.[t.key] === undefined ? '—' : formatNumber(status.counts[t.key])}
							</dd>
						</div>
					{/each}
					<div class="sm:col-span-2">
						<dt class="text-xs text-muted">Last check</dt>
						<dd class="mt-0.5 text-fg">{when(status?.checked_utc)}</dd>
					</div>
					<div class="sm:col-span-2">
						<dt class="text-xs text-muted">Last successful check</dt>
						<dd class="mt-0.5 text-fg">{when(lastSuccess)}</dd>
					</div>
				</dl>
				<div class="mt-4 space-y-2 text-sm text-muted empty:hidden">
					{#if health?.label === 'Not reporting' && !m.problem}
						<p class="text-warn">The collector has not reported in the last 3 minutes. No alerts are sent while it is not running.</p>
					{/if}
					{#if status?.error_summary}<p class="text-bad">{status.error_summary}</p>{/if}
					{#if status?.error}<p class="text-bad">Source error: {status.error.type}. Missing data does not count as zero.</p>{/if}
					{#if status && !status.full_24h_coverage}
						<p>
							The counts cover only {plural(Math.floor(status.coverage_seconds / 60), 'minute')} so far. Requests from before the collector
							was installed are not included.
						</p>
					{/if}
					{#if status?.pending_delivery}<p>An alert could not be delivered yet and will be tried again.</p>{/if}
					{#if incident}<p><a class="link" href={resolve('incidents')}>Open review incident #{incident}</a></p>{/if}
				</div>
			</Section>
		{/if}

		{#if m.config && form}
			<Section title="Alert settings" description="Reaching any one of the limits sends an alert. Waywatch never bans or stops anyone because of it.">
				<form class="space-y-5" onsubmit={save}>
					<fieldset class="space-y-5" disabled={!manage || busy}>
						<div>
							<label class="flex items-center gap-2.5 text-sm font-medium text-fg">
								<input type="checkbox" class="checkbox" bind:checked={form.enabled} /> Send alerts
							</label>
							<p class="mt-1 text-xs text-muted">When off, the collector keeps counting. Where alerts go is set in the collector.</p>
						</div>
						<div class="grid gap-4 sm:grid-cols-2">
							{#each THRESHOLDS as t (t.key)}
								<label class="block">
									<span class="label">{t.label}</span>
									<input class="input" type="number" min="1" max="1000000000" step="1" required bind:value={form.thresholds[t.key]} />
								</label>
							{/each}
							<label class="block">
								<span class="label">Seconds between two alerts</span>
								<input class="input" type="number" min="60" max="604800" step="1" required bind:value={form.cooldown_seconds} />
							</label>
							<label class="block">
								<span class="label">Quiet seconds before an incident is resolved</span>
								<input class="input" type="number" min="60" max="86400" step="1" required bind:value={form.quiet_seconds} />
							</label>
						</div>
					</fieldset>
					<p class="text-xs text-muted">
						Requests for video, images and subtitles do not count; API control and metadata requests do. A high number is a reason to
						look, not proof of abuse.
					</p>
					{#if saveError}<Notice kind="bad" title={saveError.message} hint={saveError.hint} />{/if}
					{#if manage}
						<button class="btn btn-primary" type="submit" disabled={busy}>{busy ? 'Saving…' : 'Save alert settings'}</button>
					{:else}
						<p class="text-sm text-muted">Changing these settings requires the rules.manage permission for all servers.</p>
					{/if}
				</form>
			</Section>
		{/if}
	</div>
{/if}
