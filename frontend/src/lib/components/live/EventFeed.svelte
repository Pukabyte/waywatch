<script lang="ts">
	import { resolve } from '$app/paths';
	import { clock } from '../../clock.svelte.ts';
	import { live } from '../../live.svelte.ts';
	import { formatDuration, relativeTime } from '../../format.ts';
	import UserLink from '../people/UserLink.svelte';
	import Icon, { type IconName } from '../Icon.svelte';

	interface Props {
		serverId?: number | null;
		limit?: number;
		/** Full-width layout: as many columns as fit, only as tall as its events. */
		wide?: boolean;
	}
	let { serverId = null, limit = 12, wide = false }: Props = $props();

	const items = $derived(
		live.feed.filter((e) => !serverId || e.play.server_id === serverId).slice(0, limit)
	);
	const meta: Record<string, { icon: IconName; verb: string; cls: string }> = {
		'play.started': { icon: 'play', verb: 'started', cls: 'text-ok' },
		'play.paused': { icon: 'pause', verb: 'paused', cls: 'text-warn' },
		'play.resumed': { icon: 'play', verb: 'resumed', cls: 'text-ok' },
		'play.stopped': { icon: 'stop', verb: 'stopped', cls: 'text-subtle' }
	};
</script>

<!-- Beside other content the height is fixed, so new events never push the page around. -->
<div class="{wide ? 'max-h-80' : 'h-96'} overflow-y-auto" role="region" aria-label="Event list" tabindex="-1">
	{#if items.length === 0}
		<p class="py-4 text-center text-sm text-subtle">Playback events appear here as they happen.</p>
	{:else}
		<ol class={wide ? 'grid gap-x-8 py-1.5 md:grid-cols-[repeat(auto-fill,minmax(20rem,1fr))]' : 'divide-y divide-line'}>
			{#each items as e (e.id)}
				{@const m = meta[e.topic]}
				<li class="flex items-start gap-2.5 py-2.5 text-sm">
					<Icon name={m.icon} size={14} class="mt-0.5 {m.cls}" />
					<div class="min-w-0 flex-1">
						<p class="truncate text-fg">
							<UserLink id={e.play.media_user_id} name={e.play.user_name || 'Someone'} profile={e.play.profile_name} class="font-medium" />
							<span class="text-muted">{m.verb}</span>
							{e.play.series_title ? `${e.play.series_title} · ${e.play.title}` : e.play.title}
						</p>
						<p class="truncate text-xs text-subtle">
							<span class="num">{relativeTime(e.at, clock.now)}</span> · {e.play.server_name}
							{#if e.topic === 'play.stopped'}
								· watched <span class="num">{formatDuration(e.play.watched_ms)}</span>
								· <a class="link" href={resolve('history') + `?play=${e.play.play_id}`}>details</a>
							{/if}
						</p>
					</div>
				</li>
			{/each}
		</ol>
	{/if}
</div>
