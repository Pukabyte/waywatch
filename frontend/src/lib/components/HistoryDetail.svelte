<script lang="ts">
	// Drawer with one play's details and event timeline.
	import { resolve } from '$app/paths';
	import { api, errorText } from '../api.ts';
	import { Async } from '../async.svelte.ts';
	import { can } from '../session.svelte.ts';
	import { toast } from '../toast.svelte.ts';
	import {
		codecLabel,
		formatBytes,
		formatClock,
		formatDateTime,
		formatDuration,
		formatPercent,
		formatTime,
		humanize,
		itemTitles
	} from '../format.ts';
	import { approximations, isImportedSource, kindLabel, notRecorded, type Provenance } from '../imports.ts';
	import type { HistoryDetail } from '../types.ts';
	import Dialog from './Dialog.svelte';
	import ErrorState from './ErrorState.svelte';
	import Icon, { type IconName } from './Icon.svelte';
	import MethodBadge from './MethodBadge.svelte';
	import Notice from './Notice.svelte';
	import Poster from './Poster.svelte';
	import UserLink from './people/UserLink.svelte';
	import ProviderBadge from './ProviderBadge.svelte';
	import QualityBadges from './QualityBadges.svelte';

	interface Props {
		playId: number | null;
		onclose: () => void;
		ondeleted?: (id: number) => void;
	}
	let { playId, onclose, ondeleted }: Props = $props();

	let open = $state(false);
	let confirmOpen = $state(false);
	let deleting = $state(false);
	let deleteError = $state<{ message: string; hint: string } | null>(null);
	const detail = new Async<HistoryDetail>();

	$effect(() => {
		if (playId) {
			open = true;
			const id = playId;
			void detail.run((signal) => api.get<HistoryDetail>(`/api/v1/history/${id}`, { signal }));
		} else {
			open = false;
		}
	});

	const p = $derived(detail.data?.play.id === playId ? detail.data.play : null);
	const imported = $derived(isImportedSource(p?.source));
	const provenance = new Async<Provenance>();
	$effect(() => {
		if (p && imported) {
			const id = p.id;
			void provenance.run((signal) => api.get<Provenance>(`/api/v1/history/${id}/provenance`, { signal }));
		}
	});
	const prov = $derived(p && provenance.data?.play_id === p.id ? provenance.data : null);
	const titles = $derived(p ? itemTitles(p) : null);
	const reasons = $derived(Array.isArray(p?.transcode_reasons) ? (p?.transcode_reasons ?? []) : []);

	const EVENTS: Record<string, { label: string; icon: IconName; cls: string }> = {
		start: { label: 'Started', icon: 'play', cls: 'text-ok' },
		pause: { label: 'Paused', icon: 'pause', cls: 'text-warn' },
		resume: { label: 'Resumed', icon: 'play', cls: 'text-ok' },
		seek: { label: 'Seeked', icon: 'arrow-right', cls: 'text-info' },
		stop: { label: 'Stopped', icon: 'stop', cls: 'text-muted' },
		method_change: { label: 'Playback method changed', icon: 'refresh', cls: 'text-info' },
		stall_suspected: { label: 'Stall suspected (not confirmed)', icon: 'alert', cls: 'text-warn' },
		buffer_suspected: { label: 'Buffering suspected (not confirmed)', icon: 'alert', cls: 'text-warn' },
		gap: { label: 'Observation gap', icon: 'wifi-off', cls: 'text-warn' },
		stale: { label: 'No longer reported', icon: 'help', cls: 'text-subtle' },
		error: { label: 'Error', icon: 'x-circle', cls: 'text-bad' }
	};
	const OUTCOMES: Record<string, string> = {
		completed: 'Completed — reached the watched threshold',
		abandoned: 'Abandoned — stopped before the threshold',
		interrupted: 'Interrupted — the server became unreachable',
		estimated: 'Estimated — observation had gaps',
		unknown: 'Unknown — media duration not known'
	};

	function details(d: Record<string, unknown> | null): string {
		if (!d || Object.keys(d).length === 0) return '';
		return Object.entries(d)
			.map(([k, v]) => `${humanize(k)}: ${typeof v === 'object' ? JSON.stringify(v) : typeof v === 'string' && /^[a-z]+(_[a-z]+)*$/.test(v) ? humanize(v) : String(v)}`)
			.join(' · ');
	}

	async function remove() {
		if (!p) return;
		deleting = true;
		deleteError = null;
		try {
			await api.del(`/api/v1/history/${p.id}`);
			toast('Play deleted from history.');
			confirmOpen = false;
			ondeleted?.(p.id);
			onclose();
		} catch (err) {
			deleteError = errorText(err);
		} finally {
			deleting = false;
		}
	}
</script>

<Dialog bind:open variant="drawer" title={titles?.primary ?? 'Play details'} description={titles?.secondary || undefined} onclose={onclose}>
	{#if detail.error}
		<ErrorState error={detail.error} what="this play" onretry={() => playId && detail.run((s) => api.get(`/api/v1/history/${playId}`, { signal: s }))} />
	{:else if !p}
		<div class="space-y-3" role="status" aria-label="Loading">
			<div class="skeleton h-24"></div><div class="skeleton h-40"></div>
		</div>
	{:else}
		<div class="flex gap-4">
			<Poster serverId={p.server_id} itemId={p.item_id} type={p.item_type} width={160} class="aspect-[2/3] w-20 shrink-0 rounded-md" />
			<div class="min-w-0 flex-1 space-y-1.5 text-sm">
				<p class="flex flex-wrap items-center gap-1.5">
					<MethodBadge method={p.play_method} />
					<ProviderBadge provider={p.provider} />
					{#if imported}<span class="badge text-info">Imported</span>{/if}
					{#if p.state !== 'ended'}<span class="badge text-ok">In progress</span>{/if}
				</p>
				<p class="text-muted">
					<UserLink id={p.media_user_id} name={p.user_name} profile={p.profile_name} class="font-medium text-fg" />
					on {p.server_name}
				</p>
				<p class="text-muted">{p.client}{p.device_name ? ` · ${p.device_name}` : ''}</p>
				<QualityBadges resolution={p.source_resolution} video={p.source_video_codec} />
				{#if p.ip_address}<p class="font-mono text-xs text-subtle">{p.ip_address}</p>{/if}
			</div>
		</div>

		<dl class="kv mt-5">
			<dt>Started</dt><dd>{formatDateTime(p.started_at)}</dd>
			<dt>Stopped</dt><dd>{p.stopped_at ? formatDateTime(p.stopped_at) : '—'}</dd>
			<dt>Watched</dt><dd class="num">{formatDuration(p.watched_ms)} <span class="text-subtle">(excludes pauses and seeks)</span></dd>
			<dt>Paused</dt><dd class="num">{formatDuration(p.paused_ms)}</dd>
			<dt>Media length</dt><dd class="num">{p.media_duration_ms ? formatClock(p.media_duration_ms) : 'Unknown'}</dd>
			<dt>Completion</dt><dd class="num">{formatPercent(p.completion_pct)}</dd>
			<dt>Outcome</dt><dd>{p.outcome ? (OUTCOMES[p.outcome] ?? humanize(p.outcome)) : '—'}</dd>
			{#if p.end_reason}<dt>End reason</dt><dd>{humanize(p.end_reason)}</dd>{/if}
		</dl>

		<h3 class="eyebrow mt-6 mb-2">Technical</h3>
		<dl class="kv">
			{#if p.video_decision || p.audio_decision}<dt>Decisions</dt><dd>Video {humanize(p.video_decision) || '—'} · audio {humanize(p.audio_decision) || '—'}</dd>{/if}
			{#if p.source_resolution || p.stream_resolution}<dt>Resolution</dt><dd>{p.source_resolution || '—'} → {p.stream_resolution || p.source_resolution || '—'}</dd>{/if}
			{#if p.source_video_codec || p.stream_video_codec}<dt>Video codec</dt><dd>{codecLabel(p.source_video_codec) || '—'} → {codecLabel(p.stream_video_codec) || codecLabel(p.source_video_codec) || '—'}</dd>{/if}
			{#if reasons.length}<dt>Transcode reasons</dt><dd>{reasons.map(humanize).join(', ')}</dd>{/if}
			{#if p.est_bytes}<dt>Data sent</dt><dd class="num">{formatBytes(p.est_bytes)} <span class="text-subtle">(estimated from bitrate)</span></dd>{/if}
			<dt>Recorded by</dt><dd>{humanize(p.source) || 'Waywatch'}</dd>
		</dl>

		{#if imported}
			<h3 class="eyebrow mt-6 mb-2">Imported</h3>
			{#if provenance.error}
				<ErrorState error={provenance.error} what="where this play came from" compact />
			{:else if !prov}
				<div class="skeleton h-16" role="status" aria-label="Loading"></div>
			{:else}
				<dl class="kv">
					{#if prov.import}
						<dt>Import</dt>
						<dd>
							{#if can('history.import')}
								<a class="link" href="{resolve('history/import')}?id={prov.import.id}">{kindLabel(prov.import.kind)}</a>
							{:else}
								{kindLabel(prov.import.kind)}
							{/if}
							{prov.import.file_name ? ` · ${prov.import.file_name}` : ''}
						</dd>
						<dt>Imported</dt><dd>{prov.import.committed_at ? formatDateTime(prov.import.committed_at) : '—'} by {prov.import.created_by || 'unknown'}</dd>
					{:else}
						<dt>Import</dt><dd>The import record was removed.</dd>
					{/if}
					{#if typeof prov.details?.original_id === 'string'}<dt>Original id</dt><dd class="font-mono text-xs">{prov.details.original_id}</dd>{/if}
					{#if typeof prov.details?.original_user_id === 'string'}<dt>Original user id</dt><dd class="font-mono text-xs">{prov.details.original_user_id}</dd>{/if}
					{#if notRecorded(prov.details).length}
						<dt>Not recorded by the source</dt><dd>{notRecorded(prov.details).join(', ')}</dd>
					{/if}
				</dl>
				{#each approximations(prov.details) as a (a)}<p class="mt-1 text-xs text-subtle">{a}</p>{/each}
			{/if}
		{/if}

		<h3 class="eyebrow mt-6 mb-2">Timeline</h3>
		{#if detail.data?.events.length}
			<ol class="relative ml-2 border-l border-line">
				{#each detail.data.events as ev, i (i)}
					{@const m = EVENTS[ev.kind] ?? { label: humanize(ev.kind), icon: 'dot' as IconName, cls: 'text-subtle' }}
					<li class="relative mb-3 pl-5 last:mb-0">
						<span class="absolute top-0.5 -left-[9px] grid size-4 place-items-center rounded-full bg-surface {m.cls}">
							<Icon name={m.icon} size={12} />
						</span>
						<p class="text-sm text-fg">
							{m.label}
							{#if ev.position_ms !== null}<span class="num text-muted"> at {formatClock(ev.position_ms)}</span>{/if}
						</p>
						<p class="num text-xs text-subtle">{formatTime(ev.ts, true)}{details(ev.details) ? ` · ${details(ev.details)}` : ''}</p>
					</li>
				{/each}
			</ol>
		{:else}
			<p class="text-sm text-subtle">No playback events were recorded for this play.</p>
		{/if}
	{/if}

	{#snippet footer()}
		{#if p && can('history.delete') && p.state === 'ended'}
			<button type="button" class="btn btn-ghost mr-auto text-bad" onclick={() => { deleteError = null; confirmOpen = true; }}>
				<Icon name="trash" size={14} /> Delete play
			</button>
		{/if}
		<button type="button" class="btn" onclick={() => (open = false)}>Close</button>
	{/snippet}
</Dialog>

<Dialog bind:open={confirmOpen} title="Delete this play?" size="sm" initialFocus="[data-autofocus]">
	<p class="text-sm text-muted">
		“{titles?.primary}{titles?.secondary ? ` · ${titles.secondary}` : ''}” watched by {p?.user_name} is removed from history and
		statistics. This cannot be undone.
	</p>
	{#if deleteError}<Notice kind="bad" class="mt-3" title={deleteError.message} hint={deleteError.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" data-autofocus onclick={() => (confirmOpen = false)}>Cancel</button>
		<button type="button" class="btn btn-danger" disabled={deleting} onclick={remove}>{deleting ? 'Deleting…' : 'Delete play'}</button>
	{/snippet}
</Dialog>
