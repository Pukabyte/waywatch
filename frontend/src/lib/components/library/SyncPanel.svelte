<script lang="ts">
	// Per-server library item sync: state, progress, errors and (with
	// servers.manage) turning it on or off and starting a sync now.
	import { api, errorText } from '../../api.ts';
	import { can } from '../../session.svelte.ts';
	import { clock } from '../../clock.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import { formatDuration, formatNumber, relativeTime } from '../../format.ts';
	import { passProgress, passTotal, syncPhase, type ServerStatus, type StatusResponse, type SyncPhase } from '../../library.ts';
	import Notice from '../Notice.svelte';
	import ProviderBadge from '../ProviderBadge.svelte';
	import type { ProviderKind } from '../../types.ts';

	interface Props {
		status: StatusResponse;
		onchange: () => void;
	}
	let { status, onchange }: Props = $props();

	const manage = $derived(can('servers.manage'));
	let busy = $state<number | null>(null);

	const PHASE: Record<SyncPhase, { label: string; cls: string }> = {
		unsupported: { label: 'Not supported', cls: 'badge text-subtle' },
		disabled: { label: 'Off', cls: 'badge text-subtle' },
		never: { label: 'Not synced yet', cls: 'badge text-warn' },
		running: { label: 'Syncing', cls: 'badge text-info' },
		error: { label: 'Failed', cls: 'badge text-bad' },
		complete: { label: 'Synced', cls: 'badge text-ok' }
	};

	async function setEnabled(s: ServerStatus, enabled: boolean) {
		busy = s.server_id;
		try {
			await api.patch(`/api/v1/library/sync/${s.server_id}`, { enabled });
			toast(enabled ? `Library sync turned on for ${s.server_name}.` : `Library sync turned off for ${s.server_name}.`);
			onchange();
		} catch (err) {
			toast(errorText(err).message, 'bad');
		} finally {
			busy = null;
		}
	}

	async function runNow(s: ServerStatus) {
		busy = s.server_id;
		try {
			await api.post(`/api/v1/library/sync/${s.server_id}/run`);
			toast(`Library sync of ${s.server_name} queued.`);
			onchange();
		} catch (err) {
			toast(errorText(err).message, 'bad');
		} finally {
			busy = null;
		}
	}
</script>

<section class="card" aria-labelledby="lib-sync-h">
	<header class="px-pad pt-pad pb-2">
		<h2 id="lib-sync-h" class="text-sm font-semibold">Library item tracking</h2>
		<p class="mt-0.5 text-xs text-subtle">
			Waywatch reads every item of each library in small pages
			{#if status.interval_ms > 0}every {formatDuration(status.interval_ms).replace(/ 00m$| 0h$/, '')}{:else}only when started here (the scheduled sync is
				turned off){/if}. The first complete sync records what already exists and announces nothing. Nothing on your servers
			is changed.
		</p>
	</header>
	{#if status.servers.length === 0}
		<p class="px-pad pb-pad text-sm text-muted">No servers in view.</p>
	{:else}
		<ul class="divide-y divide-line">
			{#each status.servers as s (s.server_id)}
				{@const phase = syncPhase(s)}
				{@const total = passTotal(s)}
				{@const pct = passProgress(s)}
				<li class="flex flex-col gap-2 px-pad py-3 sm:flex-row sm:items-start" data-testid="library-sync-{s.server_id}">
					<div class="min-w-0 flex-1 space-y-1">
						<p class="flex flex-wrap items-center gap-2">
							<span class="font-medium text-fg">{s.server_name}</span>
							<ProviderBadge provider={s.provider as ProviderKind} />
							<span class={PHASE[phase].cls}>{PHASE[phase].label}</span>
						</p>
						<p class="text-xs text-muted">
							{#if s.supported}
								{formatNumber(s.items)} items tracked{#if s.sync.last_complete_at}
									{' '}· last complete sync {relativeTime(s.sync.last_complete_at, clock.now)}{/if}{#if s.sync.incremental && s.sync.last_incremental_at}
									{' '}· last quick sync {relativeTime(s.sync.last_incremental_at, clock.now)}{/if}{#if s.complete}
									{' '}· last sync found {formatNumber(s.sync.last_added)} new and {formatNumber(s.sync.last_removed)} removed{/if}
							{:else}
								{s.reason || 'This server cannot list library items.'}
							{/if}
						</p>
						{#if s.sync.running}
							<p class="text-xs text-muted">
								Sync in progress: {formatNumber(s.sync.items_seen)}{#if total != null}
									{' '}of about {formatNumber(total)}{/if} items read
								{#if pct != null}
									<progress class="ml-1 h-1.5 w-24 align-middle" max="100" value={pct} aria-label="Sync progress">{pct}%</progress>
								{/if}
							</p>
						{/if}
						{#if s.sync.last_error}
							<Notice kind={s.complete ? 'warn' : 'bad'} class="mt-1">
								{s.sync.last_error}
								{#if s.sync.running}It resumes from where it stopped.{/if}
							</Notice>
						{/if}
					</div>
					{#if manage && s.supported}
						<div class="flex shrink-0 flex-wrap gap-2">
							<button
								type="button"
								class="btn btn-sm"
								disabled={busy === s.server_id || !s.sync.enabled || s.syncing}
								onclick={() => runNow(s)}
							>
								Sync now
							</button>
							<button
								type="button"
								class="btn btn-sm"
								disabled={busy === s.server_id}
								aria-pressed={s.sync.enabled}
								onclick={() => setEnabled(s, !s.sync.enabled)}
							>
								{s.sync.enabled ? 'Turn off' : 'Turn on'}
							</button>
						</div>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
</section>
