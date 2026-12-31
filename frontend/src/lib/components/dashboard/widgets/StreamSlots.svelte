<script lang="ts">
	// How many streams and video transcodes each server runs against the limits
	// an administrator set for it, and what is playing on the chosen one.
	import { resolve } from '$app/paths';
	import { directory } from '../../../directory.svelte.ts';
	import { live } from '../../../live.svelte.ts';
	import { can } from '../../../session.svelte.ts';
	import { formatNumber, itemTitles, resolutionLabel } from '../../../format.ts';
	import { slotLevel, slotNote, videoTranscoded } from '../../../streams.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { settingsOf } from '../../../dashboard/widgets.ts';
	import { fixedServerNote, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import { liveAsOf, sessionsOn } from '../../../dashboard/live-data.ts';
	import Empty from '../../Empty.svelte';
	import Icon from '../../Icon.svelte';
	import MethodBadge from '../../MethodBadge.svelte';
	import Poster from '../../Poster.svelte';
	import ServiceLogo from '../../ServiceLogo.svelte';
	import WidgetCard from '../WidgetCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const limit = $derived(Number(s.limit));
	const only = $derived(widgetServer(s.server));
	const note = $derived([fixedServerNote(s.server), liveAsOf()].filter(Boolean).join(' · '));

	const rows = $derived(
		directory.options
			.filter((o) => !only || o.id === only)
			.map((o) => {
				const sessions = sessionsOn(o.id);
				return {
					...o,
					sessions,
					meters: [
						{ label: 'Streams', what: 'stream' as const, used: sessions.length, max: o.maxStreams },
						{ label: 'Video transcodes', what: 'video transcode' as const, used: sessions.filter(videoTranscoded).length, max: o.maxVideoTranscodes }
					]
				};
			})
	);
	const notes = $derived(rows.flatMap((r) => r.meters.map((m) => ({ text: slotNote(r.name, m.what, m.used, m.max), full: slotLevel(m.used, m.max) === 'full' }))).filter((n) => n.text));
	const noLimits = $derived(rows.length > 0 && rows.every((r) => !r.maxStreams && !r.maxVideoTranscodes));

	let chosen = $state<number | null>(null);
	const current = $derived(rows.find((r) => r.id === chosen) ?? rows.find((r) => r.sessions.length) ?? rows[0]);

	const FILL = { ok: 'bg-accent', near: 'bg-warn', full: 'bg-bad' };
	const TEXT = { ok: 'text-fg', near: 'text-warn', full: 'text-bad' };
	/** Up to this many slots are drawn one by one; more become one bar. */
	const MAX_SEGMENTS = 12;
</script>

<WidgetCard id="w-{item.key}" {title} {note} href={resolve('activity')} linkLabel="Live Activity">
	{#if !live.loaded || (directory.list === null && !directory.error)}
		<div class="space-y-2 p-pad">{#each [0, 1, 2] as i (i)}<div class="skeleton h-12"></div>{/each}</div>
	{:else if !current}
		<Empty icon="servers" title="No servers are being monitored yet">
			{#if can('servers.manage')}<a class="link" href={resolve('servers')}>Add a server</a>.{/if}
		</Empty>
	{:else}
		<div class="@container flex h-full flex-col">
			<div class="grid grow content-start gap-y-4 px-pad pt-1 pb-3 @2xl:grid-cols-[minmax(0,1.25fr)_minmax(0,1fr)] @2xl:gap-x-5 @2xl:divide-x @2xl:divide-line/60">
				<ul class="space-y-1.5 @2xl:pr-5" aria-label="Servers">
					{#each rows as r (r.id)}
						<li>
							<button
								type="button"
								class="grid w-full grid-cols-2 items-center gap-x-4 gap-y-2 rounded-lg px-3 py-2.5 text-left ring-1 transition-colors ring-inset @md:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_minmax(0,1fr)] {r === current ? 'bg-accent-soft ring-accent/30' : 'ring-transparent hover:bg-hover'}"
								aria-pressed={r === current}
								onclick={() => (chosen = r.id)}
							>
								<span class="col-span-2 flex min-w-0 items-center gap-2.5 @md:col-span-1">
									<ServiceLogo kind={r.provider} size={22} />
									<span class="truncate text-sm font-medium text-fg" title={r.name}>{r.name}</span>
								</span>
								{#each r.meters as m (m.label)}
									{@const level = slotLevel(m.used, m.max)}
									<span class="block min-w-0">
										<span class="block truncate text-xs {r === current ? 'text-muted' : 'text-subtle'}">{m.label}</span>
										<span class="num block text-sm leading-6 font-semibold {TEXT[level]}">{formatNumber(m.used)}{#if m.max}<span class="font-normal text-muted">{' / '}{formatNumber(m.max)}</span>{/if}</span>
										{#if m.max > MAX_SEGMENTS}
											<span class="block h-1.5 overflow-hidden rounded-full bg-fg/10" aria-hidden="true"><span class="block h-full rounded-full {FILL[level]}" style="width: {Math.min(100, (m.used / m.max) * 100)}%"></span></span>
										{:else if m.max}
											<span class="flex gap-0.5" aria-hidden="true">{#each { length: m.max } as _, i (i)}<span class="h-1.5 flex-1 rounded-sm {i < m.used ? FILL[level] : 'bg-fg/10'}"></span>{/each}</span>
										{/if}
									</span>
								{/each}
							</button>
						</li>
					{/each}
				</ul>

				<section aria-labelledby="w-{item.key}-p" class="min-w-0">
					<h3 id="w-{item.key}-p" class="truncate text-[0.8125rem] font-semibold text-fg">Playing on {current.name}</h3>
					{#if current.sessions.length === 0}
						<p class="py-3 text-sm text-muted">Nothing is playing on this server right now.</p>
					{:else}
						<ul class="mt-1 divide-y divide-line/60">
							{#each current.sessions.slice(0, limit) as x (x.id)}
								{@const t = itemTitles(x.item)}
								<li class="relative flex items-center gap-3 py-2 transition-colors hover:bg-raised/50">
									<Poster serverId={x.server_id} itemId={x.item.image_item_id || x.item.id} type={x.item.type} width={120} class="aspect-[2/3] w-8 shrink-0 rounded" />
									<div class="min-w-0 flex-1">
										<a
											class="block truncate text-sm leading-6 font-medium text-fg after:absolute after:inset-0 hover:underline"
											href={resolve('activity') + '?session=' + encodeURIComponent(`${x.server_id}:${x.id}`)}
										>{t.primary}</a>
										<p class="truncate text-xs text-muted">{[x.user_name || 'Unknown user', resolutionLabel(x.source?.width, x.source?.height)].filter(Boolean).join(' · ')}</p>
									</div>
									<MethodBadge method={x.method} class="shrink-0" />
								</li>
							{/each}
						</ul>
						{#if current.sessions.length > limit}<p class="pt-1 text-xs text-muted">and {current.sessions.length - limit} more</p>{/if}
					{/if}
				</section>
			</div>

			{#if notes.length || (noLimits && can('servers.manage'))}
				<div class="flex flex-wrap gap-x-5 gap-y-1 border-t border-line px-pad py-2.5 text-xs">
					{#each notes as n, i (i)}
						<p class="flex items-center gap-1.5 {n.full ? 'text-bad' : 'text-warn'}"><Icon name="alert" size={13} />{n.text}</p>
					{:else}
						<p class="text-muted">Set how much each server can carry in its settings on <a class="link" href={resolve('servers')}>Servers</a>.</p>
					{/each}
				</div>
			{/if}
		</div>
	{/if}
</WidgetCard>
