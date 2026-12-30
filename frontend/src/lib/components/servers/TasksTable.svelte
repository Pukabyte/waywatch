<script lang="ts">
	// The scheduled tasks of a media server, read from the server on request.
	import { untrack } from 'svelte';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { clock } from '../../clock.svelte.ts';
	import { formatDateTime, formatDuration, formatPercent, humanize, plural, relativeTime, toMs } from '../../format.ts';
	import { taskGroups, type ServerTasks } from '../../server-log.ts';
	import Empty from '../Empty.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';

	let { serverId, note = '' }: { serverId: number; note?: string } = $props();

	const res = new Async<ServerTasks>();
	function load() {
		void res.run((signal) => api.get<ServerTasks>(`/api/v1/servers/${serverId}/tasks`, { signal }), { keep: true });
	}
	$effect(() => {
		void serverId;
		untrack(load);
	});

	const groups = $derived(taskGroups(res.data?.tasks ?? []));
	const running = $derived((res.data?.tasks ?? []).filter((t) => t.state === 'running').length);
	const failed = $derived((res.data?.tasks ?? []).filter((t) => t.last_status === 'failed').length);
	const took = (from?: string, to?: string) => {
		const a = toMs(from);
		const b = toMs(to);
		return a !== null && b !== null && b >= a ? formatDuration(b - a) : '';
	};
</script>

<div class="mb-3 flex flex-wrap items-center justify-between gap-2">
	<p class="text-sm text-muted" role="status">
		{#if res.data}
			{plural(res.data.tasks.length, 'task')}, {running} running{#if failed}, <span class="font-medium text-bad">{failed} failed last time</span>{/if}.
			<span class="text-subtle">Read {relativeTime(res.data.read_at, clock.now)}.</span>
		{:else if !res.error}
			Asking the server…
		{/if}
	</p>
	<button type="button" class="btn btn-sm" onclick={load} disabled={res.loading}>
		<Icon name="refresh" size={14} /> {res.loading ? 'Refreshing…' : 'Refresh'}
	</button>
</div>

{#if res.error}
	<ErrorState error={res.error} what="the scheduled tasks" onretry={load} />
{:else if !res.data}
	<div class="space-y-2">{#each [0, 1, 2, 3] as i (i)}<div class="skeleton h-12"></div>{/each}</div>
{:else if res.data.tasks.length === 0}
	<div class="card"><Empty icon="calendar" title="No scheduled tasks">The server listed none.</Empty></div>
{:else}
	<div class="space-y-gutter">
		{#each groups as g (g.name)}
			<section class="card overflow-hidden" aria-label={g.name}>
				<h2 class="border-b border-line px-pad py-3 text-sm font-semibold">{g.name}</h2>
				<ul class="divide-y divide-line">
					{#each g.tasks as t (t.id)}
						<li class="grid gap-x-6 gap-y-1 px-pad py-3 sm:grid-cols-[minmax(0,1fr)_12rem_15rem]">
							<div class="min-w-0">
								<p class="text-sm font-medium text-fg">{t.name}</p>
								{#if t.description}<p class="text-xs leading-5 text-muted">{t.description}</p>{/if}
								{#if t.last_status === 'failed' && t.last_error}<p class="mt-1 text-xs break-words text-bad">{t.last_error}</p>{/if}
							</div>
							<div class="text-xs text-muted">
								{#if t.schedule}<p>{t.schedule}</p>{/if}
								{#if t.next_run}<p class="text-subtle" title={formatDateTime(t.next_run)}>Next {relativeTime(t.next_run, clock.now)}</p>{/if}
							</div>
							<div class="text-xs text-muted">
								{#if t.state === 'running' || t.state === 'cancelling'}
									<p class="flex items-center justify-between font-medium text-info">
										<span>{t.state === 'running' ? 'Running' : 'Stopping'}</span>
										{#if t.progress !== undefined}<span class="num">{formatPercent(t.progress)}</span>{/if}
									</p>
									{#if t.progress !== undefined}
										<div class="mt-1 h-1.5 overflow-hidden rounded-full bg-sunken" role="progressbar" aria-label="Progress of {t.name}" aria-valuemin="0" aria-valuemax="100" aria-valuenow={Math.round(t.progress)}>
											<div class="h-full rounded-full bg-info" style="width:{t.progress}%"></div>
										</div>
									{/if}
								{:else if t.last_ended}
									<p class={t.last_status === 'failed' ? 'font-medium text-bad' : ''} title={formatDateTime(t.last_ended)}>
										{humanize(t.last_status) || 'Finished'} {relativeTime(t.last_ended, clock.now)}
									</p>
									{#if took(t.last_started, t.last_ended)}<p class="text-subtle">Took {took(t.last_started, t.last_ended)}</p>{/if}
								{:else if t.state}
									<p class="text-subtle">Not run yet</p>
								{/if}
							</div>
						</li>
					{/each}
				</ul>
			</section>
		{/each}
	</div>
	<p class="mt-3 text-xs text-subtle">Schedules are in the media server’s time zone. {note}</p>
{/if}
