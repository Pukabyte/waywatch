<script lang="ts">
	import { formatDateTime, humanize } from '../../format.ts';
	import { FINDING_SEVERITY, TONE_TEXT } from '../../ops.ts';
	import type { Finding } from '../../ops-types.ts';
	import ConfidenceBadge from './ConfidenceBadge.svelte';

	interface Props {
		finding: Finding;
		/** Opens a play's diagnosis; example plays are listed when given. */
		onplay?: (id: number) => void;
	}
	let { finding, onplay }: Props = $props();
	const sev = $derived(FINDING_SEVERITY[finding.severity] ?? FINDING_SEVERITY.info);
	let showEvidence = $state(false);
	const SOURCES: Record<string, string> = {
		play: 'Play record',
		play_event: 'Play event',
		server_check: 'Waywatch poll',
		transcode_sample: 'Transcoder sample',
		incident: 'Incident',
		reason_code: 'Server-reported reason'
	};
</script>

<article class="rounded-md border border-line bg-surface p-3">
	<div class="flex flex-wrap items-center gap-1.5">
		<span class="badge {TONE_TEXT[sev.tone]}">{sev.label}</span>
		<ConfidenceBadge confidence={finding.confidence} />
		<span class="text-xs text-subtle">{humanize(finding.category)}</span>
	</div>
	<h3 class="mt-1.5 text-sm font-semibold text-fg">{finding.title}</h3>
	<p class="mt-1 text-sm text-muted">{finding.summary}</p>
	{#if finding.caveat}
		<p class="mt-1.5 text-xs text-subtle"><span class="font-medium text-muted">Caveat:</span> {finding.caveat}</p>
	{/if}

	<div class="mt-2 flex flex-wrap items-center gap-2">
		<button type="button" class="btn btn-ghost btn-sm" aria-expanded={showEvidence} onclick={() => (showEvidence = !showEvidence)}>
			{showEvidence ? 'Hide' : 'Show'} evidence ({finding.evidence?.length ?? 0})
		</button>
		{#if onplay && finding.play_ids?.length}
			<span class="text-xs text-subtle">Example plays:</span>
			{#each finding.play_ids.slice(0, 8) as id (id)}
				<button type="button" class="link num text-xs" onclick={() => onplay(id)}>#{id}</button>
			{/each}
			{#if finding.play_ids.length > 8}<span class="text-xs text-subtle">+{finding.play_ids.length - 8} more</span>{/if}
		{/if}
	</div>

	{#if showEvidence}
		<dl class="kv mt-2 rounded-md bg-sunken p-2.5 text-xs">
			{#each finding.evidence ?? [] as ev, i (i)}
				<dt>{ev.label}</dt>
				<dd>
					<span class="text-fg">{ev.value}</span>
					<span class="text-subtle">· {SOURCES[ev.source] ?? humanize(ev.source)}{ev.ts ? ` · ${formatDateTime(ev.ts)}` : ''}</span>
				</dd>
			{/each}
		</dl>
	{/if}
</article>
