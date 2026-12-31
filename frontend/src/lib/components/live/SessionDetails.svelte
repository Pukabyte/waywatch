<script lang="ts">
	// Everything the server reported about a live stream. Its parent sets the
	// width it has to fit in (@container).
	import { sessionBitrate } from '../../live.svelte.ts';
	import { codecLabel, formatBitrate, formatDateTime, formatDuration, resolutionLabel, toMs } from '../../format.ts';
	import { audioLine } from '../../streams.ts';
	import type { LiveSession, StreamInfo } from '../../types.ts';

	let { session: s }: { session: LiveSession } = $props();
	const src = $derived<StreamInfo>(s.source ?? {});
	const srcRes = $derived(resolutionLabel(src.width, src.height));
	const outRes = $derived(resolutionLabel(s.output?.width, s.output?.height));
	const tc = $derived(s.transcode);
	const reasons = $derived(tc?.reasons ?? []);
</script>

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
