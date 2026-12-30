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
		PROVIDER_COLORS,
		providerLabel,
		resolutionLabel,
		toMs
	} from '../../format.ts';
	import { neverShrink } from '../../never-shrink.ts';
	import type { LiveSession, StreamInfo } from '../../types.ts';
	import Icon from '../Icon.svelte';
	import UserLink from '../people/UserLink.svelte';
	import MethodBadge from '../MethodBadge.svelte';
	import QualityBadges from '../QualityBadges.svelte';
	import ServiceLogo from '../ServiceLogo.svelte';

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

	// The best artwork the server has: backdrop, else poster; logo, else text.
	let missing = $state<Record<string, true>>({});
	const artId = $derived(s.item.image_item_id || s.item.id);
	const find = (urls: (string | null)[]) => urls.find((u) => u && !missing[u]);
	const art = $derived(find([isAudio ? null : imageUrl(s.server_id, artId, 'backdrop', 900), imageUrl(s.server_id, artId, 'primary', 600)]));
	const logo = $derived(isAudio ? undefined : find([imageUrl(s.server_id, artId, 'logo', 400)]));

	const PILL = 'inline-flex items-center gap-1.5 rounded-full bg-black/65 px-2.5 py-1 text-xs font-medium';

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
	<!-- Dark in both themes, because title logos are made for dark art. -->
	<div class="relative isolate flex min-h-68 flex-col justify-between gap-10 bg-(--hero) p-pad text-white dark:pb-1 [--hero:#14161b] dark:[--hero:var(--ww-surface)]">
		<div class="absolute inset-0 -z-10 overflow-hidden" aria-hidden="true">
			{#key art}
				{#if art}
					<img
						src={art}
						alt=""
						loading="lazy"
						decoding="async"
						class="absolute inset-x-0 top-0 h-3/4 w-full object-cover object-[50%_25%] [mask-image:linear-gradient(to_bottom,black_45%,transparent)]"
						onerror={() => (missing[art] = true)}
					/>
				{/if}
			{/key}
			<div class="absolute inset-0 bg-[linear-gradient(to_bottom,rgb(0_0_0/0.65),transparent_32%,rgb(0_0_0/0.15)_42%,color-mix(in_srgb,var(--hero)_88%,transparent)_68%)]"></div>
		</div>

		<p class="flex items-center gap-2 text-sm font-semibold">
			<ServiceLogo kind={s.provider} size={22} />
			<span class="min-w-0 truncate text-shadow-sm" title="{s.server_name} ({providerLabel(s.provider)})">{s.server_name}</span>
			{#if s.is_remote !== undefined && s.is_remote !== null}
				<span class="{PILL} ml-auto shrink-0"><Icon name={s.is_remote ? 'globe' : 'home'} size={12} />{s.is_remote ? 'Remote' : 'Local'}</span>
			{/if}
		</p>

		<div>
			<p class="flex flex-wrap items-center gap-1.5">
				{#if s.stall_suspected}
					<span class="{PILL} text-[#f6c667]" title="Position has not advanced while playing. Not confirmed by the client.">
						<Icon name="alert" size={11} />Stall suspected
					</span>
				{:else}
					<span class="{PILL} {s.state === 'playing' ? 'text-[#86e5ab]' : s.state === 'paused' ? 'text-[#f6c667]' : ''}">
						<Icon name={s.state === 'paused' ? 'pause' : 'play'} size={11} />{s.state === 'playing' ? 'Playing' : s.state === 'paused' ? 'Paused' : 'Unknown'}
					</span>
				{/if}
				{#if srcRes && !isAudio}<span class={PILL}>{srcRes}</span>{/if}
			</p>
			<h3 id="{id}-t" class="mt-2.5" title={titles.primary}>
				{#key logo}
					{#if logo}
						<img
							src={logo}
							alt={titles.primary}
							decoding="async"
							class="h-12 max-w-[75%] object-contain object-left-bottom drop-shadow-[0_1px_6px_rgb(0_0_0/0.6)]"
							onerror={() => (missing[logo] = true)}
						/>
					{:else}
						<span class="line-clamp-2 text-2xl leading-tight font-bold tracking-tight text-balance text-shadow-md">{titles.primary}</span>
					{/if}
				{/key}
			</h3>
			{#if titles.secondary}<p class="mt-1.5 truncate text-[0.8125rem]" title={titles.secondary}>{titles.secondary}</p>{/if}
			<p class="mt-1 flex flex-wrap items-baseline gap-x-1.5 text-[0.8125rem] text-white/75 [&_.text-muted]:text-white/75">
				<span><UserLink id={s.media_user_id} name={s.user_name || 'Unknown user'} profile={s.profile_name} class="font-medium text-white" /></span>
				<span aria-hidden="true">·</span>
				<span class="min-w-0 truncate">{s.client}{s.device_name ? ` on ${s.device_name}` : ''}</span>
				{#if s.remote_address}
					{@const a = displayAddress(s.remote_address)}
					<span aria-hidden="true">·</span>
					<span class="font-mono text-[0.6875rem]" title="IPv{a.family} {a.full}">{a.text}</span>
				{/if}
			</p>

			<div
				class="mt-3 h-1.5 overflow-hidden rounded-full bg-white/20"
				role="progressbar"
				aria-label="Playback progress"
				aria-valuemin={0}
				aria-valuemax={100}
				aria-valuenow={pct === null ? undefined : Math.round(pct)}
				aria-valuetext={pct === null ? 'Unknown' : `${formatClock(pos)} of ${formatClock(dur)}`}
			>
				{#if pct !== null}
					<div class="h-full rounded-full" style="width: {pct}%; background: {s.state === 'paused' ? 'rgb(255 255 255 / 0.5)' : (PROVIDER_COLORS[s.provider] ?? '#fff')}"></div>
				{/if}
			</div>
			<p class="num mt-1.5 flex justify-between gap-2 text-xs text-white/75">
				<span>{formatClock(pos)}{dur ? ` / ${formatClock(dur)}` : ''}</span>
				<span>
					{#if e}
						{formatDuration(e.remainingMs)} left · ends {formatTime(e.endsAt)}
					{:else if !dur}
						Duration unknown
					{/if}
				</span>
			</p>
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
