<script lang="ts">
	// What a rule did, would have done, or skipped for one match, with reasons.
	import { actionLabel, resultLabel, type ActionResult } from '../../rules.ts';

	let { actions }: { actions: ActionResult[] } = $props();

	const tone: Record<string, string> = {
		done: 'text-ok',
		queued: 'text-info',
		would: 'text-info',
		skipped: 'text-subtle',
		failed: 'text-bad'
	};
</script>

{#if actions.length === 0}
	<p class="text-xs text-subtle">No actions.</p>
{:else}
	<ul class="space-y-1">
		{#each actions as a, i (i)}
			<li class="text-xs">
				<span class="font-medium text-fg">{actionLabel(a.kind)}</span>
				{#if a.target}<span class="text-muted">{' · '}{a.target}</span>{/if}
				<span class="badge ml-1 {tone[a.status] ?? 'text-muted'}">{resultLabel(a.status)}</span>
				{#if a.reason}<span class="mt-0.5 block break-words text-muted">{a.reason}</span>{/if}
			</li>
		{/each}
	</ul>
{/if}
