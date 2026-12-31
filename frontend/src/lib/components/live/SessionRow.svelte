<script lang="ts">
	// One stream as a row of the Live Activity list. Its columns match the
	// heading on the page; in a narrow list they become two by two.
	import { onMount, untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { clock } from '../../clock.svelte.ts';
	import { livePosition, sessionBitrate } from '../../live.svelte.ts';
	import {
		eta,
		formatBitrate,
		formatClock,
		formatDuration,
		formatTime,
		humanize,
		itemTitles,
		progressPct,
		PROVIDER_COLORS,
		resolutionLabel
	} from '../../format.ts';
	import { audioLine, streamLine } from '../../streams.ts';
	import type { LiveSession, StreamInfo } from '../../types.ts';
	import Icon from '../Icon.svelte';
	import MethodBadge from '../MethodBadge.svelte';
	import Poster from '../Poster.svelte';
	import ServiceLogo from '../ServiceLogo.svelte';
	import UserLink from '../people/UserLink.svelte';
	import SessionDetails from './SessionDetails.svelte';

	interface Props {
		session: LiveSession;
		/** Opened from a link: scroll here and show the details. */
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

	const id = $derived(`row-${s.server_id}-${s.id}`.replace(/[^\w-]/g, '_'));
	const titles = $derived(itemTitles(s.item));
	const pos = $derived(livePosition(s, observedAt, clock.now));
	const pct = $derived(progressPct(pos, s.item.duration_ms));
	const e = $derived(s.state === 'playing' ? eta(pos, s.item.duration_ms, clock.now) : null);
	const isAudio = $derived(s.item.type === 'track' || s.item.type === 'audiobook');
	const artId = $derived(s.item.image_item_id || s.item.id);
	const src = $derived<StreamInfo>(s.source ?? {});
	const out = $derived<StreamInfo>(s.output ?? src);
	const tc = $derived(s.transcode);
	const res = (x: StreamInfo) => (isAudio ? '' : resolutionLabel(x.width, x.height));

	const facts = $derived([
		{ label: 'Source', icon: 'film' as const, lines: lines(src) },
		{
			label: 'Playback',
			icon: 'monitor' as const,
			lines: s.output ? lines(s.output) : [s.method === 'transcode' ? 'Not reported' : 'Same as the source']
		},
		{
			label: s.method === 'transcode' ? 'Transcoder' : 'Time',
			icon: s.method === 'transcode' ? ('cpu' as const) : ('history' as const),
			lines: [
				[tc?.hw_accel ? `Hardware (${tc.hw_accel.toUpperCase()})` : '', typeof tc?.speed === 'number' ? `${tc.speed.toFixed(1)}× speed` : ''].filter(Boolean).join(' · '),
				(tc?.reasons ?? []).map(humanize).join(', '),
				e ? `${formatDuration(e.remainingMs)} left · ends ${formatTime(e.endsAt)}` : s.state === 'paused' ? 'Paused' : 'Time left unknown'
			].filter(Boolean)
		}
	]);

	function lines(x: StreamInfo): string[] {
		return [streamLine({ ...x, bitrate: undefined }, res(x)), audioLine(x), [x.container?.toUpperCase(), x.bitrate ? formatBitrate(x.bitrate) : ''].filter(Boolean).join(' · ')].filter(Boolean);
	}
</script>

<li bind:this={el} class="transition-colors {expanded ? 'bg-raised/40 shadow-[inset_3px_0_0_var(--ww-accent)]' : 'hover:bg-raised/50'}" aria-labelledby="{id}-t">
	<div
		class="relative grid grid-cols-2 items-center gap-x-5 gap-y-2.5 py-3 pr-pad pl-pad @4xl:grid-cols-[minmax(0,2.2fr)_minmax(0,1.2fr)_minmax(0,1.1fr)_minmax(0,1.3fr)_minmax(0,1.2fr)] @4xl:pr-14"
	>
		<div class="col-span-2 flex min-w-0 items-center gap-3 pr-9 @4xl:col-span-1 @4xl:pr-0">
			<Poster
				serverId={s.server_id}
				itemId={artId}
				kind={isAudio ? 'primary' : 'backdrop'}
				type={s.item.type}
				width={240}
				class="h-10 w-16 shrink-0 rounded-md"
			/>
			<div class="min-w-0">
				<h3 id="{id}-t" class="truncate text-sm font-semibold tracking-tight text-fg" title={titles.primary}>
					<!-- The whole row opens the details; links in the row stay above. -->
					<button type="button" class="after:absolute after:inset-0" aria-expanded={expanded} aria-controls="{id}-d" onclick={() => (expanded = !expanded)}>{titles.primary}</button>
				</h3>
				<p class="truncate text-xs leading-5 text-muted" title={titles.secondary}>{titles.secondary || humanize(s.item.type)}</p>
			</div>
		</div>

		<div class="min-w-0">
			<p class="truncate text-sm font-medium text-fg">
				<UserLink id={s.media_user_id} name={s.user_name || 'Unknown user'} profile={s.profile_name} class="relative z-10" />
			</p>
			<p class="truncate text-xs leading-5 text-muted" title="{s.client}{s.device_name ? ` on ${s.device_name}` : ''}">{s.device_name || s.client}</p>
		</div>

		<p class="flex min-w-0 items-center gap-2 text-sm text-muted">
			<ServiceLogo kind={s.provider} size={18} /><span class="truncate" title={s.server_name}>{s.server_name}</span>
		</p>

		<div class="min-w-0">
			<p class="flex items-center justify-between gap-2 text-xs">
				{#if s.stall_suspected}
					<span class="flex items-center gap-1.5 text-warn" title="Position has not advanced while playing. Not confirmed by the client."><Icon name="alert" size={11} />Stalled?</span>
				{:else}
					<span class="flex items-center gap-1.5 {s.state === 'playing' ? 'text-ok' : s.state === 'paused' ? 'text-warn' : 'text-muted'}">
						<Icon name={s.state === 'paused' ? 'pause' : 'play'} size={11} />{s.state === 'playing' ? 'Playing' : s.state === 'paused' ? 'Paused' : 'Unknown'}
					</span>
				{/if}
				<span class="num text-muted">{formatClock(pos)}</span>
			</p>
			<div
				class="mt-2 h-1.5 overflow-hidden rounded-full bg-fg/10"
				role="progressbar"
				aria-label="Playback progress"
				aria-valuemin={0}
				aria-valuemax={100}
				aria-valuenow={pct === null ? undefined : Math.round(pct)}
				aria-valuetext={pct === null ? 'Unknown' : `${formatClock(pos)} of ${formatClock(s.item.duration_ms)}`}
			>
				{#if pct !== null}<div class="h-full rounded-full bg-subtle" style="width: {pct}%; {s.state === 'paused' ? '' : `background: ${PROVIDER_COLORS[s.provider]}`}"></div>{/if}
			</div>
		</div>

		<div class="min-w-0">
			<MethodBadge method={s.method} />
			<p class="num mt-0.5 truncate text-xs leading-5 text-muted">{[res(out), formatBitrate(sessionBitrate(s))].filter((v) => v && v !== '—').join(' · ')}</p>
		</div>

		<Icon name={expanded ? 'chevron-up' : 'chevron-down'} size={16} class="pointer-events-none absolute top-6 right-5 text-subtle @4xl:top-[calc(50%-0.5rem)]" />
	</div>

	{#if expanded}
		<div id="{id}-d" class="@container px-pad pt-1 pb-4 text-xs">
			<div class="grid gap-x-5 gap-y-4 @2xl:grid-cols-[auto_repeat(3,minmax(0,1fr))]">
				<Poster
					serverId={s.server_id}
					itemId={artId}
					kind={isAudio ? 'primary' : 'backdrop'}
					type={s.item.type}
					width={400}
					class="hidden aspect-video w-44 rounded-lg @2xl:block"
				/>
				{#each facts as f (f.label)}
					<div class="min-w-0">
						<h4 class="mb-1.5 flex items-center gap-1.5 text-muted"><Icon name={f.icon} size={14} />{f.label}</h4>
						{#each f.lines as line, i (i)}
							<p class="num leading-5 [overflow-wrap:anywhere] {i === 0 ? 'font-semibold text-fg' : 'text-muted'}">{line}</p>
						{/each}
					</div>
				{/each}
			</div>
			<div class="mt-3 flex flex-wrap items-start gap-1">
				<details class="min-w-0 grow open:basis-full open:order-last">
					<summary class="w-fit cursor-pointer rounded-md py-1.5 text-muted hover:text-fg">All details</summary>
					<div class="@container pt-3"><SessionDetails session={s} /></div>
				</details>
				{#if s.play_id}
					<a class="btn btn-ghost btn-sm" href={resolve('history') + `?play=${s.play_id}`}><Icon name="history" size={14} /> History</a>
				{/if}
				{#if canMessage}
					<button type="button" class="btn btn-ghost btn-sm" onclick={() => onmessage?.(s)}><Icon name="message" size={14} /> Message</button>
				{/if}
				{#if canStop}
					<button type="button" class="btn btn-ghost btn-sm text-bad hover:text-bad" onclick={() => onstop?.(s)}><Icon name="stop" size={14} /> Stop</button>
				{/if}
			</div>
		</div>
	{/if}
</li>
