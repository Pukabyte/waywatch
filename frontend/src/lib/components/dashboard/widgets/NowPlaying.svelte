<script lang="ts">
	import { resolve } from '$app/paths';
	import { clock } from '../../../clock.svelte.ts';
	import { live, livePosition } from '../../../live.svelte.ts';
	import { directory } from '../../../directory.svelte.ts';
	import { can } from '../../../session.svelte.ts';
	import { imageUrl } from '../../../api.ts';
	import { eta, formatDuration, itemTitles, progressPct, PROVIDER_COLORS, resolutionLabel, toMs } from '../../../format.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { settingsOf } from '../../../dashboard/widgets.ts';
	import { fixedServerNote, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import { liveAsOf, sessionsOn } from '../../../dashboard/live-data.ts';
	import Poster from '../../Poster.svelte';
	import MethodBadge from '../../MethodBadge.svelte';
	import Empty from '../../Empty.svelte';
	import UserLink from '../../people/UserLink.svelte';
	import WidgetCard from '../WidgetCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const limit = $derived(Number(s.limit));
	const sessions = $derived(sessionsOn(widgetServer(s.server)));
	const note = $derived([fixedServerNote(s.server), liveAsOf()].filter(Boolean).join(' · '));
	// Backdrops the server does not have; those rows show the poster's colours.
	let missing = $state<Record<string, true>>({});
	const noServers = $derived((directory.list ?? live.servers).length === 0);
</script>

<WidgetCard id="w-{item.key}" {title} {note} href={resolve('activity')} linkLabel="Live Activity">
	{#if !live.loaded}
		<div class="space-y-2 p-pad">{#each [0, 1, 2] as i (i)}<div class="skeleton h-12"></div>{/each}</div>
	{:else if sessions.length === 0}
		<Empty icon="activity" title="Nothing is playing right now">
			{#if noServers}
				No servers are being monitored yet.
				{#if can('servers.manage')}<a class="link" href={resolve('servers')}>Add a server</a>.{/if}
			{:else}
				Streams appear here the moment they start.
			{/if}
		</Empty>
	{:else}
		<div class="flex h-full flex-col">
		<ul class="flex grow flex-col divide-y divide-line/60">
			{#each sessions.slice(0, limit) as x (`${x.server_id}:${x.id}`)}
				{@const t = itemTitles(x.item)}
				{@const pos = livePosition(x, toMs(live.snapshots[x.server_id]?.observed_at), clock.now)}
				{@const pct = progressPct(pos, x.item.duration_ms)}
				{@const left = x.state === 'playing' ? eta(pos, x.item.duration_ms, clock.now) : null}
				{@const res = resolutionLabel(x.source?.width, x.source?.height)}
				{@const audio = x.item.type === 'track' || x.item.type === 'audiobook'}
				{@const artId = x.item.image_item_id || x.item.id}
				{@const art = imageUrl(x.server_id, artId, 'primary', 120)}
				{@const backdrop = audio ? null : imageUrl(x.server_id, artId, 'backdrop', 600)}
				<li class="@container relative isolate flex max-h-32 grow items-center gap-3.5 px-pad py-3 transition-colors hover:bg-raised/50">
					{#if backdrop && !missing[backdrop]}
						<!-- Faint until the badges, which have their own background, so the text stays readable. -->
						<div class="pointer-events-none absolute inset-y-0 right-0 -z-10 w-[max(20rem,45%)] opacity-20 [mask-image:linear-gradient(to_left,black,rgb(0_0_0/0.3)_11rem,transparent)] sm:opacity-60 sm:dark:opacity-90 dark:[mask-image:linear-gradient(to_left,black_5rem,rgb(0_0_0/0.2)_10rem,transparent)]" aria-hidden="true">
							<img src={backdrop} alt="" loading="lazy" decoding="async" class="size-full object-cover object-[50%_30%]" onerror={() => (missing[backdrop] = true)} />
						</div>
					{:else if art}
						<!-- The poster's colours, washed across its row and faded out by a mask. -->
						<div class="pointer-events-none absolute inset-0 -z-10 overflow-hidden [mask-image:linear-gradient(to_right,black,transparent_75%)]" aria-hidden="true">
							<img src={art} alt="" loading="lazy" class="absolute inset-0 size-full scale-125 object-cover opacity-30 blur-2xl saturate-150" />
						</div>
					{/if}
					<Poster serverId={x.server_id} itemId={x.item.image_item_id || x.item.id} type={x.item.type} width={120} class="aspect-[2/3] w-11 shrink-0 rounded-md shadow-md ring-1 ring-white/10" />
					<div class="min-w-0 flex-1">
						<p class="text-sm font-semibold tracking-tight text-fg">
							<a
								class="block truncate leading-6 after:absolute after:inset-0 hover:underline"
								href={resolve('activity') + '?session=' + encodeURIComponent(`${x.server_id}:${x.id}`)}
								title="Show this stream's details"
							>{t.primary}{t.secondary ? ` · ${t.secondary}` : ''}</a>
						</p>
						<p class="truncate text-xs leading-6 text-muted"><UserLink id={x.media_user_id} name={x.user_name} profile={x.profile_name} class="relative z-10 inline-block max-w-full truncate align-bottom leading-6" /> · {x.client} · {x.server_name}</p>
						<div class="mt-1.5 flex items-center gap-2.5">
							<div class="h-1.5 flex-1 overflow-hidden rounded-full bg-fg/10" aria-hidden="true">
								{#if pct !== null}<div class="h-full rounded-full bg-subtle" style="width: {pct}%; {x.state === 'paused' ? '' : `background: ${PROVIDER_COLORS[x.provider]}`}"></div>{/if}
							</div>
							{#if left}<span class="num shrink-0 text-xs leading-none text-muted">{formatDuration(left.remainingMs)} left</span>{/if}
						</div>
					</div>
					<div class="hidden min-w-32 shrink-0 flex-col items-end gap-1.5 sm:flex @lg:pl-10 [&_.badge]:bg-surface/90">
						<span class="flex items-center gap-1.5">
							{#if res && !audio}<span class="badge text-muted">{res}</span>{/if}
							<MethodBadge method={x.method} />
						</span>
						<span class="badge {x.state === 'paused' ? 'text-warn' : 'text-muted'}">{#if x.state !== 'paused'}<span class="eq" aria-hidden="true"><i></i><i></i><i></i></span>{/if}{x.state === 'paused' ? 'Paused' : 'Playing'}</span>
					</div>
				</li>
			{/each}
		</ul>
		{#if sessions.length > limit}
			<p class="border-t border-line px-pad py-2 text-xs text-muted">
				and {sessions.length - limit} more on <a class="link" href={resolve('activity')}>Live Activity</a>
			</p>
		{/if}
		</div>
	{/if}
</WidgetCard>
