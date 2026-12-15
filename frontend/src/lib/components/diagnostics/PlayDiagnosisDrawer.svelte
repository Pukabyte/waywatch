<script lang="ts">
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import {
		codecLabel,
		formatBitrate,
		formatDateTime,
		formatDuration,
		formatTime,
		humanize,
		methodLabel
	} from '../../format.ts';
	import { FINDING_SEVERITY, TONE_BG, TONE_TEXT } from '../../ops.ts';
	import type { PlayDiagnosis, TimelineSource } from '../../ops-types.ts';
	import Dialog from '../Dialog.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Notice from '../Notice.svelte';
	import FindingCard from './FindingCard.svelte';

	interface Props {
		open: boolean;
		playId: number | null;
	}
	let { open = $bindable(), playId }: Props = $props();

	const diag = new Async<PlayDiagnosis>();
	function load() {
		if (playId === null) return;
		const id = playId;
		void diag.run((signal) => api.get<PlayDiagnosis>(`/api/v1/diagnostics/plays/${id}`, { signal }));
	}
	$effect(() => {
		if (open && playId !== null) load();
	});

	const SOURCE_LABEL: Record<TimelineSource, string> = {
		play: 'Playback',
		server_check: 'Waywatch poll',
		incident: 'Incident',
		maintenance: 'Maintenance',
		transcoder: 'Transcoder'
	};

	const p = $derived(diag.data?.play);
	const title = $derived(p ? (p.series_title ? `${p.series_title} · ${p.title}` : p.title) : 'Play diagnosis');
	const height = (h: number | null | undefined) => (h ? `${h}p` : '');
</script>

<Dialog bind:open {title} description="Findings and a timeline that lines up playback events with Waywatch's polls of the server." variant="drawer">
	{#if diag.error}
		<ErrorState error={diag.error} what="this play's diagnosis" onretry={load} />
	{:else if diag.loading && !diag.data}
		<div class="space-y-2"><div class="skeleton h-6"></div><div class="skeleton h-24"></div><div class="skeleton h-40"></div></div>
	{:else if diag.data && p}
		{@const d = diag.data}
		<div class="space-y-5">
			<dl class="kv">
				<dt>Viewer</dt>
				<dd>{p.user_name || '—'} on {p.client || 'unknown client'}{p.device_name ? ` (${p.device_name})` : ''}</dd>
				<dt>Server</dt>
				<dd>{p.server_name}</dd>
				<dt>Started</dt>
				<dd>{formatDateTime(p.started_at)} · watched {formatDuration(p.watched_ms)}</dd>
				<dt>Method</dt>
				<dd>
					{methodLabel(p.play_method)}
					{#if p.video_decision || p.audio_decision}
						<span class="text-subtle">· video {p.video_decision || '—'}, audio {p.audio_decision || '—'}</span>
					{/if}
				</dd>
				<dt>Source</dt>
				<dd>
					{[codecLabel(p.source_video_codec), height(p.source_height), formatBitrate(p.source_bitrate)].filter((x) => x && x !== '—').join(' · ') || '—'}
				</dd>
				<dt>Stream</dt>
				<dd>
					{[codecLabel(p.stream_video_codec), height(p.stream_height), formatBitrate(p.stream_bitrate)].filter((x) => x && x !== '—').join(' · ') || '—'}
				</dd>
				{#if p.transcode_reasons?.length}
					<dt>Reasons reported</dt>
					<dd class="font-mono text-xs">{p.transcode_reasons.join(', ')}</dd>
				{/if}
				{#if p.subtitle_codec}
					<dt>Subtitles</dt>
					<dd>{p.subtitle_codec}{p.subtitle_burn_in ? ' · burned in' : ''}</dd>
				{/if}
			</dl>

			<section aria-labelledby="diag-findings">
				<h3 id="diag-findings" class="eyebrow mb-2">Findings</h3>
				{#if d.findings.length === 0}
					<p class="text-sm text-muted">
						No problems found in the data Waywatch has for this play. This does not prove the viewer saw none: Waywatch only sees what the media server reports.
					</p>
				{:else}
					<div class="space-y-2">
						{#each d.findings as f, i (i)}<FindingCard finding={f} />{/each}
					</div>
				{/if}
			</section>

			{#if d.transcoder}
				{@const t = d.transcoder}
				<section aria-labelledby="diag-transcoder">
					<h3 id="diag-transcoder" class="eyebrow mb-2">Transcoder samples</h3>
					<dl class="kv text-sm">
						<dt>Samples</dt>
						<dd class="num">{t.samples} ({t.speed_samples} with speed)</dd>
						{#if t.avg_speed !== null}<dt>Average speed</dt><dd class="num">{t.avg_speed.toFixed(2)}×</dd>{/if}
						{#if t.min_speed !== null}<dt>Lowest speed</dt><dd class="num">{t.min_speed.toFixed(2)}×</dd>{/if}
						{#if t.slow_samples > 0}<dt>Below real time</dt><dd class="num">{t.slow_samples} samples</dd>{/if}
						{#if t.min_lead_ms !== null}<dt>Smallest buffer ahead</dt><dd class="num">{formatDuration(t.min_lead_ms)}</dd>{/if}
						{#if t.max_cpu !== null}<dt>Highest server CPU</dt><dd class="num">{t.max_cpu.toFixed(0)}%</dd>{/if}
						{#if t.hw_accel}<dt>Hardware acceleration</dt><dd>{t.hw_accel}</dd>{/if}
					</dl>
				</section>
			{/if}

			<section aria-labelledby="diag-timeline">
				<h3 id="diag-timeline" class="eyebrow mb-1">Timeline</h3>
				<p class="mb-2 text-xs text-subtle">
					{d.checks.total} polls during the play, {d.checks.failed} failed · observed from the {d.checks.observed_from}
				</p>
				{#if d.timeline.length === 0}
					<p class="text-sm text-muted">No events recorded.</p>
				{:else}
					<ol class="relative space-y-2 border-l border-line pl-4">
						{#each d.timeline as item, i (i)}
							{@const tone = FINDING_SEVERITY[item.severity]?.tone ?? 'muted'}
							<li class="relative">
								<span class="absolute top-1.5 -left-[1.3rem] size-2 rounded-full {item.severity === 'info' ? 'bg-line-strong' : TONE_BG[tone]}" aria-hidden="true"></span>
								<p class="text-sm">
									<span class="num text-xs text-subtle">{formatTime(item.ts, true)}</span>
									<span class="badge ml-1 {item.source === 'play' ? 'text-muted' : TONE_TEXT[tone === 'muted' ? 'info' : tone]}">{SOURCE_LABEL[item.source] ?? humanize(item.source)}</span>
									<span class="ml-1 text-fg">{item.label}</span>
								</p>
								{#if item.detail}<p class="text-xs break-words text-muted">{item.detail}</p>{/if}
							</li>
						{/each}
					</ol>
				{/if}
			</section>

			<Notice kind="info">
				Server-side data cannot prove what a viewer saw. Buffering is only ever reported as suspected, and reachability is measured from the Waywatch host.
			</Notice>
		</div>
	{/if}
</Dialog>
