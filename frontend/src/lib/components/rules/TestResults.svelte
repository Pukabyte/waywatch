<script lang="ts">
	// Results of "Test now" or "Replay": what would have matched and what the
	// rule would have done. Nothing here was acted on.
	import { directory } from '../../directory.svelte.ts';
	import { formatDateTime, formatDuration, plural } from '../../format.ts';
	import type { TestResult } from '../../rules.ts';
	import Notice from '../Notice.svelte';
	import ActionResults from './ActionResults.svelte';
	import MatchSessions from './MatchSessions.svelte';

	/** subject: what a "Test now" evaluates (default: current sessions). */
	let { result, subject = 'current session' }: { result: TestResult; subject?: string } = $props();

	const replay = $derived(result.mode === 'replay');
</script>

<div class="space-y-3">
	<Notice kind="info">
		{#if replay}
			Replayed {formatDateTime(result.from)} to {formatDateTime(result.to)} against {plural(result.scanned, 'record')}. Nothing
			was sent or stopped.
		{:else}
			Evaluated {plural(result.scanned, subject)} at {formatDateTime(result.to)}. Nothing was sent or stopped.
		{/if}
	</Notice>

	<p class="text-sm text-fg">
		{#if replay}
			{result.fired === 0
				? 'The rule would not have fired.'
				: `The rule would have fired ${plural(result.fired, 'time')}.`}
			{#if result.cooldowns > 0}
				<span class="text-muted">{plural(result.cooldowns, 'more match', 'more matches')} fell inside a cooldown.</span>
			{/if}
		{:else}
			{result.matches.length === 0
				? 'Nothing matches right now.'
				: result.matches.length === 1
					? '1 subject matches right now.'
					: `${plural(result.matches.length, 'subject')} match right now.`}
		{/if}
	</p>

	{#if result.truncated}
		<Notice kind="warn" title="Results were cut short">
			The range held more data than one test examines. Try fewer days or narrower filters.
		</Notice>
	{/if}

	{#if result.notes.length}
		<ul class="list-disc space-y-0.5 pl-5 text-xs text-muted">
			{#each result.notes as n, i (i)}<li>{n}</li>{/each}
		</ul>
	{/if}

	{#if result.matches.length}
		<ol class="divide-y divide-line rounded-md border border-line">
			{#each result.matches as m, i (i)}
				<li class="space-y-1.5 px-3 py-2">
					<div class="flex flex-wrap items-center gap-1.5">
						{#if replay}<span class="num text-xs text-muted">{formatDateTime(m.at)}</span>{/if}
						<span class="text-sm font-medium text-fg">{m.subject}</span>
						{#if m.server_id}<span class="text-xs text-subtle">{directory.name(m.server_id)}</span>{/if}
						{#if m.decision === 'cooldown'}
							<span class="badge text-subtle">In cooldown</span>
						{:else if m.decision === 'fire'}
							<span class="badge text-warn">Would fire</span>
						{/if}
					</div>
					<p class="text-xs text-muted">
						{m.summary}{#if m.held_seconds}<span>{' · '}held {formatDuration(m.held_seconds * 1000)}</span>{/if}
					</p>
					<ActionResults actions={m.actions} />
					<MatchSessions sessions={m.sessions} targets={m.targets} />
				</li>
			{/each}
		</ol>
	{/if}
</div>
