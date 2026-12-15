<script lang="ts">
	import { resolve } from '$app/paths';
	import { api } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { live, livePosition, sessionBitrate } from '#lib/live.svelte.ts';
	import { directory, scope } from '#lib/directory.svelte.ts';
	import { can } from '#lib/session.svelte.ts';
	import { chartColors } from '#lib/charts.ts';
	import { stackedOption } from '#lib/components/analytics/options.ts';
	import { bucketLabel, browserTz, DAY_MS, startOfDay } from '#lib/stats.ts';
	import {
		formatBitrate,
		formatDuration,
		formatNumber,
		formatTime,
		itemTitles,
		progressPct,
		relativeTime,
		toMs
	} from '#lib/format.ts';
	import type { HistoryList, Timeseries, TopList } from '#lib/types.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import StatTile from '#lib/components/StatTile.svelte';
	import ChartCard from '#lib/components/ChartCard.svelte';
	import TopListCard from '#lib/components/analytics/TopList.svelte';
	import Poster from '#lib/components/Poster.svelte';
	import MethodBadge from '#lib/components/MethodBadge.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import StatusDot from '#lib/components/StatusDot.svelte';

	const canLive = can('activity.view');
	const sessions = $derived(live.sessions.filter((s) => !scope.serverId || s.server_id === scope.serverId));
	const servers = $derived(live.servers.filter((s) => !scope.serverId || s.server_id === scope.serverId));
	const liveLoading = $derived(canLive && !live.loaded);
	const liveUnavailable = canLive ? null : 'Requires the live activity permission';
	const viewers = $derived(new Set(sessions.map((s) => `${s.server_id}:${s.user_id || s.user_name}`)).size);
	const byMethod = (m: string) => sessions.filter((s) => s.method === m).length;
	const bandwidth = $derived(sessions.reduce((n, s) => n + sessionBitrate(s), 0));
	const online = $derived(servers.filter((s) => s.status === 'online').length);
	const asOf = $derived(
		live.status !== 'live' && live.lastUpdate ? `as of ${formatTime(live.lastUpdate, true)}` : ''
	);

	// ---------------------------------------------------------------- history & stats
	const daily = new Async<Timeseries>();
	const recent = new Async<HistoryList>();
	const topMovies = new Async<TopList>();
	const topShows = new Async<TopList>();

	function loadDaily() {
		const to = Date.now();
		const from = startOfDay(to - 29 * DAY_MS);
		void daily.run((signal) =>
			api.get<Timeseries>('/api/v1/stats/timeseries', {
				query: { bucket: 'day', from, to, server_id: scope.serverId, tz: browserTz() },
				signal
			})
		);
	}
	function loadRecent() {
		void recent.run((signal) =>
			api.get<HistoryList>('/api/v1/history', { query: { limit: 8, server_id: scope.serverId }, signal })
		);
	}
	function loadTop() {
		const to = Date.now();
		const from = to - 7 * DAY_MS;
		for (const [a, kind] of [
			[topMovies, 'movie'],
			[topShows, 'show']
		] as const) {
			void a.run((signal) =>
				api.get<TopList>('/api/v1/stats/top', {
					query: { kind, from, to, server_id: scope.serverId, limit: 5 },
					signal
				})
			);
		}
	}

	$effect(() => {
		void scope.serverId;
		if (can('stats.view')) {
			loadDaily();
			loadTop();
		}
		if (can('history.view')) loadRecent();
	});

	// A finished play should show up in "Recently watched" without polling.
	let lastFeed = 0;
	$effect(() => {
		const top = live.feed[0];
		if (top && top.id !== lastFeed && top.topic === 'play.stopped' && can('history.view')) {
			lastFeed = top.id;
			loadRecent();
		}
	});

	const dailyOption = $derived.by(() => {
		const pts = daily.data?.points ?? [];
		if (!pts.length) return null;
		const c = chartColors();
		return stackedOption(
			c,
			pts.map((p) => bucketLabel(p.t, 'day')),
			[
				{ name: 'Direct play', color: c.dp, values: pts.map((p) => p.direct_play) },
				{ name: 'Direct stream', color: c.ds, values: pts.map((p) => p.direct_stream) },
				{ name: 'Transcode', color: c.tc, values: pts.map((p) => p.transcode) }
			]
		);
	});
	const dailyTable = $derived(
		daily.data
			? {
					columns: ['Day', 'Plays', 'Direct play', 'Direct stream', 'Transcode'],
					rows: daily.data.points.map((p) => [
						bucketLabel(p.t, 'day'),
						p.plays,
						p.direct_play,
						p.direct_stream,
						p.transcode
					])
				}
			: null
	);
	const totalPlays = $derived((daily.data?.points ?? []).reduce((n, p) => n + p.plays, 0));
</script>

<PageHeader title="Overview" description="What is playing now, and what has been watched lately." />

<!-- Live tiles -->
<section aria-label="Live summary" class="grid grid-cols-2 gap-gutter md:grid-cols-3 xl:grid-cols-5">
	<StatTile label="Active streams" value={formatNumber(sessions.length)} sub={asOf || 'right now'} loading={liveLoading} unavailable={liveUnavailable} />
	<StatTile label="Unique viewers" value={formatNumber(viewers)} sub="watching now" loading={liveLoading} unavailable={liveUnavailable} />
	<div class="card card-pad col-span-2 flex min-w-0 flex-col gap-1 md:col-span-1">
		<p class="eyebrow">Playback methods</p>
		{#if liveLoading}
			<div class="skeleton h-7 w-28"></div>
		{:else if liveUnavailable}
			<p class="text-2xl font-semibold text-subtle">—</p>
			<p class="text-xs text-subtle">{liveUnavailable}</p>
		{:else}
			<dl class="grid grid-cols-3 gap-2">
				{#each [['direct_play', 'Direct play', 'text-m-dp'], ['direct_stream', 'Direct stream', 'text-m-ds'], ['transcode', 'Transcode', 'text-m-tc']] as [m, l, cls] (m)}
					<div class="flex min-w-0 flex-col">
						<dt class="order-2 flex items-center gap-1 truncate text-xs text-muted"><span class="size-2 shrink-0 rounded-sm bg-current {cls}" aria-hidden="true"></span>{l}</dt>
						<dd class="num order-1 text-2xl leading-8 font-semibold text-fg">{byMethod(m)}</dd>
					</div>
				{/each}
			</dl>
		{/if}
	</div>
	<StatTile
		label="Bandwidth"
		value={formatBitrate(bandwidth)}
		sub="estimated from bitrates"
		loading={liveLoading}
		unavailable={liveUnavailable ?? (sessions.length && !bandwidth ? 'Servers did not report bitrates' : null)}
	/>
	<StatTile
		label="Servers online"
		value={`${online} / ${servers.length}`}
		sub={servers.length - online > 0 ? `${servers.length - online} offline or unknown` : servers.length ? 'all online' : 'none monitored'}
		loading={liveLoading}
		unavailable={liveUnavailable}
	/>
</section>

<div class="mt-gutter grid grid-cols-1 gap-gutter xl:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
	<!-- Live sessions -->
	<section class="card" aria-labelledby="ov-live">
		<header class="flex items-center justify-between border-b border-line px-pad py-3">
			<h2 id="ov-live" class="text-sm font-semibold">Playing now</h2>
			{#if canLive}<a class="link text-xs" href={resolve('activity')}>Live Activity <Icon name="arrow-right" size={12} class="inline" /></a>{/if}
		</header>
		{#if !canLive}
			<div class="p-pad"><ErrorState error={new Error('Requires the activity.view permission.')} what="live activity" compact /></div>
		{:else if liveLoading}
			<div class="space-y-2 p-pad">{#each [0, 1, 2] as i (i)}<div class="skeleton h-12"></div>{/each}</div>
		{:else if sessions.length === 0}
			<Empty icon="activity" title="Nothing is playing right now">
				{#if servers.length === 0}
					No servers are being monitored yet.
					{#if can('servers.manage')}<a class="link" href={resolve('servers')}>Add a server</a>.{/if}
				{:else}
					Streams appear here the moment they start.
				{/if}
			</Empty>
		{:else}
			<ul class="divide-y divide-line">
				{#each sessions.slice(0, 6) as s (`${s.server_id}:${s.id}`)}
					{@const t = itemTitles(s.item)}
					{@const pos = livePosition(s, toMs(live.snapshots[s.server_id]?.observed_at), clock.now)}
					{@const pct = progressPct(pos, s.item.duration_ms)}
					<li class="flex items-center gap-3 px-pad py-row">
						<Poster serverId={s.server_id} itemId={s.item.image_item_id || s.item.id} type={s.item.type} width={80} class="aspect-[2/3] w-8 shrink-0 rounded" />
						<div class="min-w-0 flex-1">
							<p class="truncate text-sm font-medium text-fg">{t.primary}{t.secondary ? ` · ${t.secondary}` : ''}</p>
							<p class="truncate text-xs text-muted">{s.user_name} · {s.client} · {s.server_name}</p>
							<div class="mt-1 h-1 overflow-hidden rounded-full bg-raised" aria-hidden="true">
								{#if pct !== null}<div class="h-full {s.state === 'paused' ? 'bg-subtle' : 'bg-accent'}" style="width: {pct}%"></div>{/if}
							</div>
						</div>
						<div class="hidden shrink-0 flex-col items-end gap-1 sm:flex">
							<MethodBadge method={s.method} />
							<span class="text-xs {s.state === 'paused' ? 'text-warn' : 'text-subtle'}">{s.state === 'paused' ? 'Paused' : 'Playing'}</span>
						</div>
					</li>
				{/each}
			</ul>
			{#if sessions.length > 6}
				<p class="border-t border-line px-pad py-2 text-xs text-muted">and {sessions.length - 6} more on <a class="link" href={resolve('activity')}>Live Activity</a></p>
			{/if}
		{/if}
		{#if canLive && servers.some((s) => s.status !== 'online')}
			<ul class="space-y-1 border-t border-line px-pad py-2 text-xs">
				{#each servers.filter((s) => s.status !== 'online') as s (s.server_id)}
					<li class="flex flex-wrap items-center gap-x-2"><StatusDot status={s.status} /> <span class="text-fg">{s.server_name}</span> <span class="min-w-0 text-muted">{s.message ?? ''}</span></li>
				{/each}
			</ul>
		{/if}
	</section>

	<!-- Recent history -->
	<section class="card" aria-labelledby="ov-recent">
		<header class="flex items-center justify-between border-b border-line px-pad py-3">
			<h2 id="ov-recent" class="text-sm font-semibold">Recently watched</h2>
			{#if can('history.view')}<a class="link text-xs" href={resolve('history')}>History <Icon name="arrow-right" size={12} class="inline" /></a>{/if}
		</header>
		{#if !can('history.view')}
			<div class="p-pad"><ErrorState error={new Error('Requires the history.view permission.')} what="history" compact /></div>
		{:else if recent.error}
			<div class="p-pad"><ErrorState error={recent.error} what="recent history" onretry={loadRecent} /></div>
		{:else if !recent.data}
			<div class="space-y-2 p-pad">{#each [0, 1, 2, 3] as i (i)}<div class="skeleton h-9"></div>{/each}</div>
		{:else if recent.data.items.length === 0}
			<Empty icon="history" title="No finished plays yet">Plays are recorded when they end.</Empty>
		{:else}
			<ul class="divide-y divide-line">
				{#each recent.data.items as h (h.id)}
					{@const t = itemTitles(h)}
					<li>
						<a href={resolve('history') + `?play=${h.id}`} class="flex items-center gap-3 px-pad py-row hover:bg-hover">
							<div class="min-w-0 flex-1">
								<p class="truncate text-sm text-fg">{t.primary}{t.secondary ? ` · ${t.secondary}` : ''}</p>
								<p class="truncate text-xs text-muted">{h.user_name} · <span class="num">{relativeTime(h.stopped_at ?? h.started_at, clock.now)}</span></p>
							</div>
							<span class="num shrink-0 text-xs text-muted">{formatDuration(h.watched_ms)}</span>
						</a>
					</li>
				{/each}
			</ul>
		{/if}
	</section>
</div>

{#if can('stats.view')}
	<div class="mt-gutter grid grid-cols-1 gap-gutter xl:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
		<ChartCard
			title="Plays per day"
			note={daily.data ? `${formatNumber(totalPlays)} plays in the last 30 days, by playback method. A play counts on the day it started.` : 'Last 30 days, by playback method.'}
			option={dailyOption}
			label="Stacked bar chart of plays per day over the last 30 days, split into direct play, direct stream and transcode."
			loading={daily.loading}
			error={daily.error}
			empty={!!daily.data && totalPlays === 0}
			table={dailyTable}
			onretry={loadDaily}
			height={260}
		/>
		<div class="grid gap-gutter sm:grid-cols-2 xl:grid-cols-1 2xl:grid-cols-2">
			<TopListCard title="Top movies this week" kind="movie" items={topMovies.data?.items ?? null} loading={topMovies.loading} error={topMovies.error} onretry={loadTop} note="By plays in the last 7 days." />
			<TopListCard title="Top shows this week" kind="show" items={topShows.data?.items ?? null} loading={topShows.loading} error={topShows.error} onretry={loadTop} note="By plays in the last 7 days." />
		</div>
	</div>
{/if}

{#if directory.list && directory.list.length === 0 && can('servers.manage')}
	<div class="card mt-gutter">
		<Empty icon="servers" title="Add your first media server">
			Waywatch needs an Emby, Jellyfin or Silo server to monitor.
			{#snippet action()}<a class="btn btn-primary" href={resolve('servers') + '?add=1'}>Add a server</a>{/snippet}
		</Empty>
	</div>
{/if}
