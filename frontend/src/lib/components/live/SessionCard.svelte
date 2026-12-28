<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { imageUrl } from '../../api.ts';
	import { clock } from '../../clock.svelte.ts';
	import { livePosition, sessionBitrate } from '../../live.svelte.ts';
	import {
		channelsLabel,
		codecLabel,
		eta,
		formatBitrate,
		formatClock,
		displayAddress,
		formatDateTime,
		formatDuration,
		formatTime,
		humanize,
		itemTitles,
		progressPct,
		resolutionLabel,
		toMs
	} from '../../format.ts';
	import { neverShrink } from '../../never-shrink.ts';
	import type { LiveSession, StreamInfo } from '../../types.ts';
	import Icon from '../Icon.svelte';
	import UserLink from '../people/UserLink.svelte';
	import MethodBadge from '../MethodBadge.svelte';
	import Poster from '../Poster.svelte';
	import ProviderBadge from '../ProviderBadge.svelte';
	import QualityBadges from '../QualityBadges.svelte';

	interface Props {
		session: LiveSession;
		/** Opened from a link: scroll here, show the details and highlight it. */
		focused?: boolean;
		observedAt: number | null;
		canMessage?: boolean;
		canStop?: boolean;
		onmessage?: (s: LiveSession) => void;
		onstop?: (s: LiveSession) => void;
	}
	let { session: s, focused = false, observedAt, canMessage = false, canStop = false, onmessage, onstop }: Props = $props();

	let expanded = $state(untrack(() => focused));
	let el: HTMLElement;
	onMount(() => {
		if (focused) el.scrollIntoView({ block: 'center' });
	});
	const id = $derived(`sess-${s.server_id}-${s.id}`.replace(/[^\w-]/g, '_'));
	const titles = $derived(itemTitles(s.item));
	const pos = $derived(livePosition(s, observedAt, clock.now));
	const dur = $derived(s.item.duration_ms ?? 0);
	const pct = $derived(progressPct(pos, dur));
	const e = $derived(s.state === 'playing' ? eta(pos, dur, clock.now) : null);
	const out = $derived<StreamInfo>(s.output ?? s.source ?? {});
	const src = $derived<StreamInfo>(s.source ?? {});
	const srcRes = $derived(resolutionLabel(src.width, src.height));
	const outRes = $derived(resolutionLabel(out.width, out.height));
	const tc = $derived(s.transcode);
	const reasons = $derived(tc?.reasons ?? []);
	// What the server is doing beyond the playback method itself.
	const delivery = $derived(
		[
			tc?.video_decision && tc.video_decision === tc.audio_decision
				? `Video and audio ${humanize(tc.video_decision).toLowerCase()}`
				: [
						tc?.video_decision ? `Video ${humanize(tc.video_decision).toLowerCase()}` : '',
						tc?.audio_decision ? `Audio ${humanize(tc.audio_decision).toLowerCase()}` : ''
					],
			tc?.hw_accel ? tc.hw_accel.toUpperCase() : '',
			src.subtitle_codec || out.subtitle_codec
				? `${codecLabel(out.subtitle_codec || src.subtitle_codec)} subtitles${s.subtitle_burn_in ? ' burned in' : ''}`
				: ''
		]
			.flat()
			.filter(Boolean)
	);
	const isAudio = $derived(s.item.type === 'track' || s.item.type === 'audiobook');

	function streamLine(x: StreamInfo, res: string): string {
		return [res, codecLabel(x.video_codec), x.hdr && x.hdr !== 'SDR' ? x.hdr : '', formatBitrate(x.bitrate)]
			.filter((v) => v && v !== '—')
			.join(' · ');
	}
	function audioLine(x: StreamInfo): string {
		return [codecLabel(x.audio_codec), channelsLabel(x.audio_channels)].filter(Boolean).join(' ');
	}
</script>

<article
	bind:this={el}
	class="card flex flex-col overflow-hidden transition-colors hover:border-line-strong {focused ? 'ring-2 ring-accent' : ''}"
	use:neverShrink={!expanded}
	aria-labelledby="{id}-t"
>
	<div class="relative isolate flex gap-4 overflow-hidden p-pad">
		{#if !isAudio && imageUrl(s.server_id, s.item.image_item_id || s.item.id, 'primary', 180)}
			<!-- Faded out by a mask, so no edge shows where the artwork's tint ends. -->
			<div class="pointer-events-none absolute inset-0 -z-10 overflow-hidden [mask-image:linear-gradient(to_bottom,black,transparent)]">
				<img
					src={imageUrl(s.server_id, s.item.image_item_id || s.item.id, 'primary', 180)}
					alt=""
					aria-hidden="true"
					class="pointer-events-none absolute inset-0 -z-10 size-full scale-150 object-cover opacity-30 blur-2xl saturate-150"
				/>
			</div>
		{/if}
		<Poster
			serverId={s.server_id}
			itemId={s.item.image_item_id || s.item.id}
			type={s.item.type}
			width={180}
			class="{isAudio ? 'aspect-square w-24' : 'aspect-[2/3] w-20'} shrink-0 rounded-lg shadow-xl ring-1 ring-white/10 sm:w-24"
		/>
		<div class="min-w-0 flex-1">
			<div class="flex items-start gap-2">
				<div class="min-w-0 flex-1">
					<h3 id="{id}-t" class="truncate text-base font-semibold tracking-tight text-fg" title={titles.primary}>{titles.primary}</h3>
					{#if titles.secondary}<p class="truncate text-sm text-muted" title={titles.secondary}>{titles.secondary}</p>{/if}
				</div>
					{#if s.stall_suspected}
					<span
						class="inline-flex shrink-0 items-center gap-1 text-xs font-medium text-warn"
						title="Position has not advanced while playing. Not confirmed by the client."
					>
						<Icon name="alert" size={12} />Stall suspected
					</span>
				{:else}
				<span
						class="badge shrink-0 {s.state === 'playing' ? 'text-ok' : s.state === 'paused' ? 'text-warn' : 'text-subtle'}"
					>
						<Icon name={s.state === 'paused' ? 'pause' : 'play'} size={12} />
						{s.state === 'playing' ? 'Playing' : s.state === 'paused' ? 'Paused' : 'Unknown'}
					</span>
				{/if}
			</div>

			<p class="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
				<span class="inline-flex items-center gap-1">
					<Icon name="user" size={12} class="text-subtle" /><UserLink id={s.media_user_id} name={s.user_name || 'Unknown user'} profile={s.profile_name} class="font-medium text-fg" />
				</span>
				<span aria-hidden="true" class="text-subtle">·</span>
				<span class="truncate">{s.client}{s.device_name ? ` on ${s.device_name}` : ''}</span>
			</p>
			<p class="mt-1 flex flex-wrap items-center gap-1.5 text-xs text-muted">
				<span class="truncate">{s.server_name}</span>
				<ProviderBadge provider={s.provider} />
				{#if s.is_remote === true}
					<span class="badge text-info"><Icon name="globe" size={13} />Remote</span>
				{:else if s.is_remote === false}
					<span class="badge text-muted"><Icon name="home" size={13} />Local</span>
				{/if}
				{#if s.remote_address}
					{@const a = displayAddress(s.remote_address)}
					<span class="inline-flex items-center gap-1 font-mono text-[0.6875rem] text-subtle" title={a.full}>
						<span class="rounded border border-line px-1 text-[0.625rem] leading-4">IPv{a.family}</span>{a.text}
					</span>
				{/if}
			</p>
		</div>
	</div>

	<!-- Progress -->
	<div class="px-pad">
		<div class="flex items-center justify-between text-xs text-muted">
			<span class="num">{formatClock(pos)}{dur ? ` / ${formatClock(dur)}` : ''}</span>
			<span class="num">
				{#if e}
					{formatDuration(e.remainingMs)} left · ends {formatTime(e.endsAt)}
				{:else if !dur}
					Duration unknown
				{/if}
			</span>
		</div>
		<div
			class="mt-1.5 h-2 overflow-hidden rounded-full bg-fg/10"
			role="progressbar"
			aria-label="Playback progress"
			aria-valuemin={0}
			aria-valuemax={100}
			aria-valuenow={pct === null ? undefined : Math.round(pct)}
			aria-valuetext={pct === null ? 'Unknown' : `${formatClock(pos)} of ${formatClock(dur)}`}
		>
			{#if pct !== null}
				<div class="h-full rounded-full {s.state === 'paused' ? 'bg-subtle' : 'bg-gradient-to-r from-accent/70 to-accent shadow-[0_0_12px_var(--ww-accent)]'}" style="width: {pct}%"></div>
			{/if}
		</div>
	</div>

	<!-- Stream summary -->
	<div class="mt-3 space-y-1.5 px-pad text-xs">
		{#if !isAudio}
			<QualityBadges resolution={srcRes} video={src.video_codec} hdr={src.hdr} audio={src.audio_codec} channels={src.audio_channels} release={s.release} />
		{/if}
		<div class="flex flex-wrap items-center gap-1.5">
			<MethodBadge method={s.method} />
			{#if delivery.length}<span class="text-muted">{delivery.join(' · ')}</span>{/if}
		</div>
		{#if !isAudio && (streamLine(src, srcRes) || streamLine(out, outRes))}
			<p class="flex flex-wrap items-center gap-1.5 text-muted">
				<span class="text-subtle">Video</span>
				<span class="text-fg">{streamLine(src, srcRes) || 'unknown'}</span>
				{#if s.output && streamLine(out, outRes) !== streamLine(src, srcRes)}
					<Icon name="arrow-right" size={12} class="text-subtle" label="becomes" />
					<span class="text-fg">{streamLine(out, outRes)}</span>
				{/if}
			</p>
		{/if}
		{#if audioLine(src)}
			<p class="flex flex-wrap items-center gap-1.5 text-muted">
				<span class="text-subtle">Audio</span>
				<span class="text-fg">{audioLine(src)}</span>
				{#if s.output && audioLine(out) && audioLine(out) !== audioLine(src)}
					<Icon name="arrow-right" size={12} class="text-subtle" label="becomes" />
					<span class="text-fg">{audioLine(out)}</span>
				{/if}
			</p>
		{/if}
		{#if typeof tc?.speed === 'number'}
			<p><span class="text-subtle">Speed</span> <span class="num {tc.speed < 1 ? 'font-medium text-warn' : 'text-fg'}">{tc.speed.toFixed(1)}×</span></p>
		{/if}
		{#if reasons.length}
			<p class="text-muted"><span class="text-subtle">Transcode reasons</span> {reasons.map(humanize).join(', ')}</p>
		{/if}
	</div>

	<div class="min-h-3 flex-1"></div>
	<!-- Footer actions -->
	<div class="flex flex-wrap items-center gap-1 border-t border-line px-2 py-1.5">
		<button
			type="button"
			class="btn btn-ghost btn-sm"
			aria-expanded={expanded}
			aria-controls="{id}-d"
			onclick={() => (expanded = !expanded)}
		>
			<Icon name={expanded ? 'chevron-up' : 'chevron-down'} size={14} /> Details
		</button>
		{#if s.play_id}
			<a class="btn btn-ghost btn-sm" href={resolve('history') + `?play=${s.play_id}`}>
				<Icon name="history" size={14} /> History
			</a>
		{/if}
		<span class="flex-1"></span>
		{#if canMessage}
			<button type="button" class="btn btn-ghost btn-sm" onclick={() => onmessage?.(s)}>
				<Icon name="message" size={14} /> Message
			</button>
		{/if}
		{#if canStop}
			<button type="button" class="btn btn-ghost btn-sm text-bad hover:text-bad" onclick={() => onstop?.(s)}>
				<Icon name="stop" size={14} /> Stop
			</button>
		{/if}
	</div>

	{#if expanded}
		<div id="{id}-d" class="@container border-t border-line bg-sunken/40 px-pad py-3 text-xs">
			<div class="grid gap-4 @2xl:grid-cols-2">
				<section>
					<h4 class="eyebrow mb-2">Source → delivered</h4>
					<table class="w-full text-xs">
						<caption class="sr-only">Stream details: source and delivered</caption>
						<thead>
							<tr class="text-subtle"><th scope="col" class="pb-1 text-left font-normal"></th><th scope="col" class="pb-1 text-left font-normal">Source</th><th scope="col" class="pb-1 text-left font-normal">Delivered{s.output_last_reported ? ' (last reported)' : ''}</th></tr>
						</thead>
						<tbody class="num text-fg">
							{#each [
								['Container', src.container?.toUpperCase(), s.output?.container?.toUpperCase()],
								['Resolution', src.width ? `${src.width}×${src.height} (${srcRes})` : '', s.output?.width ? `${s.output.width}×${s.output.height} (${outRes})` : ''],
								['Video codec', codecLabel(src.video_codec), codecLabel(s.output?.video_codec)],
								['Frame rate', src.framerate ? `${src.framerate.toFixed(3).replace(/\.?0+$/, '')} fps` : '', s.output?.framerate ? `${s.output.framerate.toFixed(3).replace(/\.?0+$/, '')} fps` : ''],
								['Dynamic range', src.hdr, s.output?.hdr],
								['Bitrate', src.bitrate ? formatBitrate(src.bitrate) : '', s.output?.bitrate ? formatBitrate(s.output.bitrate) : ''],
								['Audio', audioLine(src), s.output ? audioLine(s.output) : ''],
								['Subtitles', codecLabel(src.subtitle_codec), codecLabel(s.output?.subtitle_codec)]
							] as row (row[0])}
								{#if row[1] || row[2]}
									<tr>
										<th scope="row" class="py-0.5 pr-3 text-left font-normal text-subtle">{row[0]}</th>
										<td class="py-0.5 pr-3">{row[1] || '—'}</td>
										<td class="py-0.5">{row[2] || (s.output ? '—' : 'Not reported')}</td>
									</tr>
								{/if}
							{/each}
						</tbody>
					</table>
					{#if s.output_last_reported}
						<p class="mt-2 text-subtle">Last values reported by Emby. Current delivered details are unavailable for this paused session.</p>
					{:else if s.provider === 'emby' && s.method === 'transcode' && !s.output}
						<p class="mt-2 text-subtle">Emby reports transcoding but has not supplied delivered stream details.</p>
					{/if}
				</section>
				<section>
					<h4 class="eyebrow mb-2">Session</h4>
					<dl class="kv text-xs">
						{#if s.stall_suspected}<dt>Stall suspected</dt><dd>Position has not advanced while playing. Not confirmed by the client.</dd>{/if}
						{#if tc}
							<dt>Decisions</dt>
							<dd>Video {tc.video_decision || '—'}, audio {tc.audio_decision || '—'}</dd>
							{#if typeof tc.framerate === 'number'}<dt>Transcoder</dt><dd class="num">{tc.framerate.toFixed(0)} fps{typeof tc.speed === 'number' ? ` · ${tc.speed.toFixed(2)}× realtime` : ''}</dd>{/if}
							{#if typeof tc.progress === 'number'}<dt>Transcoded</dt><dd class="num">{tc.progress.toFixed(0)}% of item</dd>{/if}
							{#if typeof tc.cpu_usage === 'number'}<dt>CPU</dt><dd class="num">{tc.cpu_usage.toFixed(0)}%</dd>{/if}
							<dt>HW acceleration</dt><dd>{tc.hw_accel || 'None reported'}</dd>
							{#if reasons.length}<dt>Reason codes</dt><dd class="font-mono text-[0.6875rem] [overflow-wrap:anywhere]">{reasons.join(', ')}</dd>{/if}
						{/if}
						<dt>Bandwidth</dt><dd class="num">{formatBitrate(sessionBitrate(s))} <span class="text-subtle">(estimated)</span></dd>
						<dt>Watched</dt><dd class="num">{formatDuration(s.watched_ms)} <span class="text-subtle">· paused {formatDuration(s.paused_ms)}</span></dd>
						<dt>Started</dt><dd>{formatDateTime(s.started_at)}</dd>
						{#if toMs(s.last_activity)}<dt>Last activity</dt><dd>{formatDateTime(s.last_activity)}</dd>{/if}
						<dt>Client</dt><dd>{s.client}{s.client_version ? ` ${s.client_version}` : ''}</dd>
						<dt>Device</dt><dd>{s.device_name || '—'}</dd>
						<dt>Session ID</dt><dd class="font-mono text-[0.6875rem] break-all">{s.id}</dd>
					</dl>
				</section>
			</div>
		</div>
	{/if}
</article>
