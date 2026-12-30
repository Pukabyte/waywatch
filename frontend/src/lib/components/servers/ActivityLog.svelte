<script lang="ts">
	// The activity log of a media server, read from the server page by page.
	import { untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, errorText } from '../../api.ts';
	import { formatDateTime, humanize } from '../../format.ts';
	import { mergeEntries, type ServerLogEntry, type ServerLogPage } from '../../server-log.ts';
	import Empty from '../Empty.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';

	let { serverId, note = '' }: { serverId: number; note?: string } = $props();

	let entries = $state<ServerLogEntry[] | null>(null);
	let next = $state('');
	let loading = $state(false);
	let error = $state<unknown>(null);
	let moreError = $state<{ message: string; hint: string } | null>(null);
	let run = 0;

	async function load(more = false) {
		const mine = ++run;
		loading = true;
		moreError = null;
		try {
			const res = await api.get<ServerLogPage>(`/api/v1/servers/${serverId}/activity-log`, {
				query: { limit: 50, cursor: more ? next : undefined }
			});
			if (mine !== run) return;
			entries = more ? mergeEntries(entries ?? [], res.entries) : mergeEntries([], res.entries);
			next = res.next_cursor;
			error = null;
		} catch (err) {
			if (mine !== run) return;
			if (more) moreError = errorText(err);
			else error = err;
		} finally {
			if (mine === run) loading = false;
		}
	}
	$effect(() => {
		void serverId;
		untrack(() => {
			entries = null;
			void load();
		});
	});
</script>

<div class="mb-3 flex flex-wrap items-center justify-between gap-2">
	<p class="text-sm text-muted">Newest first, as the media server wrote it.</p>
	<button type="button" class="btn btn-sm" onclick={() => load()} disabled={loading}>
		<Icon name="refresh" size={14} /> Refresh
	</button>
</div>

{#if error}
	<ErrorState {error} what="the activity log" onretry={() => load()} />
{:else if !entries}
	<div class="space-y-2">{#each [0, 1, 2, 3] as i (i)}<div class="skeleton h-12"></div>{/each}</div>
{:else if entries.length === 0}
	<div class="card"><Empty icon="report" title="The activity log is empty" /></div>
{:else}
	<div class="card overflow-hidden">
		<ul class="divide-y divide-line" aria-label="Activity log">
			{#each entries as e (e.id)}
				<li class="grid gap-x-6 gap-y-1 px-pad py-3 sm:grid-cols-[11rem_minmax(0,1fr)_12rem]">
					<p class="num text-xs leading-5 text-subtle">{formatDateTime(e.time)}</p>
					<div class="min-w-0">
						<p class="flex items-start gap-1.5 text-sm break-words text-fg">
							{#if e.severity !== 'info'}
								<Icon name="alert" size={14} class="mt-0.5 shrink-0 {e.severity === 'error' ? 'text-bad' : 'text-warn'}" />
								<span class="sr-only">{humanize(e.severity)}:</span>
							{/if}
							<span class="min-w-0">{e.title}</span>
						</p>
						{#if e.detail}<p class="text-xs leading-5 break-words text-muted">{e.detail}</p>{/if}
					</div>
					<div class="text-xs leading-5 text-muted sm:text-right">
						{#if e.media_user_id}<a class="link" href={resolve(`users/${e.media_user_id}`)}>{e.user_name}</a>{/if}
						{#if e.address}<p class="font-mono text-subtle">{e.address}</p>{/if}
					</div>
				</li>
			{/each}
		</ul>
	</div>
	{#if moreError}<Notice kind="bad" class="mt-3" title={moreError.message} hint={moreError.hint} />{/if}
	<div class="mt-3 flex justify-center">
		{#if next}
			<button type="button" class="btn btn-sm" onclick={() => load(true)} disabled={loading}>{loading ? 'Loading…' : 'Load more'}</button>
		{:else}
			<p class="text-xs text-subtle">End of the activity log.</p>
		{/if}
	</div>
	{#if note}<p class="mt-3 text-xs text-subtle">{note}</p>{/if}
{/if}
