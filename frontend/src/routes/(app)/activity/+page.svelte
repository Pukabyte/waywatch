<script lang="ts">
	import { page } from '$app/state';
	import { live, sessionBitrate } from '#lib/live.svelte.ts';
	import { directory, scope } from '#lib/directory.svelte.ts';
	import { can } from '#lib/session.svelte.ts';
	import { hasCap } from '#lib/capabilities.ts';
	import { formatBitrate, formatNumber, providerLabel, toMs } from '#lib/format.ts';
	import type { LiveSession } from '#lib/types.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import SessionCard from '#lib/components/live/SessionCard.svelte';
	import SessionActions, { type ActionKind } from '#lib/components/live/SessionActions.svelte';
	import EventFeed from '#lib/components/live/EventFeed.svelte';
	import StatusDot from '#lib/components/StatusDot.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import { ApiError } from '#lib/api.ts';

	let provider = $state('');
	let stateFilter = $state('');
	let method = $state('');
	let target = $state<{ kind: ActionKind; session: LiveSession } | null>(null);

	const snapshots = $derived(live.servers.filter((s) => !scope.serverId || s.server_id === scope.serverId));
	const all = $derived(live.sessions.filter((s) => !scope.serverId || s.server_id === scope.serverId));
	const sessions = $derived(
		all.filter(
			(s) =>
				(!provider || s.provider === provider) &&
				(!stateFilter || s.state === stateFilter) &&
				(!method || s.method === method)
		)
	);
	const focusKey = $derived(page.url.searchParams.get('session'));
	const providers = $derived([...new Set(live.servers.map((s) => s.provider))]);
	const observed = (sid: number) => toMs(live.snapshots[sid]?.observed_at);
	const bandwidth = $derived(all.reduce((n, s) => n + sessionBitrate(s), 0));
	const counts = $derived({
		dp: all.filter((s) => s.method === 'direct_play').length,
		ds: all.filter((s) => s.method === 'direct_stream').length,
		tc: all.filter((s) => s.method === 'transcode').length
	});

	function caps(sid: number) {
		return directory.list?.find((s) => s.id === sid)?.capabilities ?? null;
	}
	const forbidden = new ApiError(403, 'forbidden', 'You do not have permission to view live activity.', 'activity.view');
</script>

<PageHeader title="Live Activity" description="Every stream on every server, updated as it happens.">
	{#snippet actions()}
		<div class="flex flex-wrap items-center gap-2">
			{#if providers.length > 1}
				<label class="sr-only" for="f-prov">Platform</label>
				<select id="f-prov" class="select w-auto py-1 text-xs" bind:value={provider}>
					<option value="">All platforms</option>
					{#each providers as p (p)}<option value={p}>{providerLabel(p)}</option>{/each}
				</select>
			{/if}
			<label class="sr-only" for="f-state">State</label>
			<select id="f-state" class="select w-auto py-1 text-xs" bind:value={stateFilter}>
				<option value="">Any state</option>
				<option value="playing">Playing</option>
				<option value="paused">Paused</option>
			</select>
			<label class="sr-only" for="f-method">Playback method</label>
			<select id="f-method" class="select w-auto py-1 text-xs" bind:value={method}>
				<option value="">Any method</option>
				<option value="direct_play">Direct play</option>
				<option value="direct_stream">Direct stream</option>
				<option value="transcode">Transcode</option>
			</select>
		</div>
	{/snippet}
</PageHeader>

{#if live.forbidden || !can('activity.view')}
	<ErrorState error={forbidden} what="live activity" />
{:else}
	<section class="card mb-5 overflow-hidden" aria-label="Playback snapshot" aria-live="polite">
		<div class="grid divide-y divide-line sm:grid-cols-3 sm:divide-x sm:divide-y-0">
			<div class="px-pad py-3">
				<p class="eyebrow">Live now</p>
				<p class="mt-1"><span class="num text-2xl font-semibold tracking-tight text-fg">{formatNumber(all.length)}</span> <span class="text-sm text-muted">{all.length === 1 ? 'stream' : 'streams'}</span></p>
			</div>
			<div class="px-pad py-3">
				<p class="eyebrow">Playback method</p>
				<p class="mt-1 text-sm text-muted"><span class="num font-semibold text-fg">{counts.dp}</span> direct play <span class="text-subtle">·</span> <span class="num font-semibold text-fg">{counts.ds}</span> direct stream <span class="text-subtle">·</span> <span class="num font-semibold text-fg">{counts.tc}</span> transcode</p>
			</div>
			<div class="px-pad py-3">
				<p class="eyebrow">Estimated bandwidth</p>
				<p class="num mt-1 text-2xl font-semibold tracking-tight text-fg">{formatBitrate(bandwidth)}</p>
			</div>
		</div>
		{#if sessions.length !== all.length}
			<p class="border-t border-line bg-raised/35 px-pad py-2 text-xs text-subtle">Showing {sessions.length} streams matching the current filters.</p>
		{/if}
	</section>

	{#if snapshots.some((s) => s.status !== 'online')}
		<ul class="mb-5 space-y-2">
			{#each snapshots.filter((s) => s.status !== 'online') as snap (snap.server_id)}
				<li class="flex flex-wrap items-center gap-2 rounded-md border border-line bg-surface px-3 py-2 text-sm">
					<StatusDot status={snap.status} />
					<span class="font-medium">{snap.server_name}</span>
					{#if snap.message}<span class="text-muted">— {snap.message}</span>{/if}
					<span class="text-xs text-subtle">Sessions on this server may be missing or out of date.</span>
				</li>
			{/each}
		</ul>
	{/if}

	<div class="grid grid-cols-1 gap-gutter xl:grid-cols-[minmax(0,1fr)_20rem]">
		<section aria-label="Sessions">
			{#if !live.loaded}
				<div class="grid gap-gutter md:grid-cols-2">
					{#each [0, 1] as i (i)}<div class="skeleton h-64 rounded-card"></div>{/each}
				</div>
			{:else if sessions.length === 0}
				<div class="card">
					<Empty icon="activity" title={all.length ? 'No streams match the filters' : 'Nothing is playing right now'}>
						{#if !all.length}
							{#if snapshots.length === 0}
								No servers are being monitored yet.
							{:else}
								New streams appear here within seconds of starting.
							{/if}
						{/if}
					</Empty>
				</div>
			{:else}
				<div class="grid items-start gap-gutter md:grid-cols-2 2xl:grid-cols-3">
					{#each sessions as s (`${s.server_id}:${s.id}`)}
						<SessionCard
							session={s}
							focused={focusKey === `${s.server_id}:${s.id}`}
							observedAt={observed(s.server_id)}
							canMessage={can('streams.message') && hasCap(caps(s.server_id), 'send_message')}
							canStop={can('streams.terminate') && hasCap(caps(s.server_id), 'stop_playback')}
							onmessage={(x) => (target = { kind: 'message', session: x })}
							onstop={(x) => (target = { kind: 'stop', session: x })}
						/>
					{/each}
				</div>
			{/if}
		</section>

		<aside class="card self-start overflow-hidden" aria-labelledby="feed-h">
			<div class="border-b border-line bg-raised/35 px-pad py-3">
				<h2 id="feed-h" class="text-sm font-semibold tracking-tight">Recent events</h2>
				<p class="mt-0.5 text-xs text-subtle">The latest playback changes across this scope.</p>
			</div>
			<div class="px-pad">
				<EventFeed serverId={scope.serverId} limit={20} />
			</div>
		</aside>
	</div>
{/if}

<SessionActions bind:target />
