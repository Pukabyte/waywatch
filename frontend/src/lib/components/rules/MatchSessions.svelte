<script lang="ts">
	// The sessions behind a match, collapsed by default.
	import { formatBitrate, formatDateTime, humanize, methodLabel } from '../../format.ts';
	import type { RuleSession } from '../../rules.ts';

	let { sessions, targets = [] }: { sessions: RuleSession[]; targets?: RuleSession[] } = $props();

	const targetIds = $derived(new Set(targets.map((t) => `${t.server_id}:${t.session_id}`)));
</script>

{#if sessions.length}
	<details class="mt-1">
		<summary class="cursor-pointer text-xs text-muted">
			{sessions.length === 1 ? '1 session' : `${sessions.length} sessions`}{targets.length
				? `, ${targets.length} targeted`
				: ''}
		</summary>
		<ul class="mt-1 space-y-1 border-l border-line pl-3">
			{#each sessions as s, i (i)}
				<li class="text-xs text-muted">
					<span class="text-fg">{s.title || 'Unknown item'}</span>
					· {s.user || s.user_id}
					· {s.client}{s.device ? ` on ${s.device}` : ''}
					· {s.server_name}
					· {methodLabel(s.method)}{s.transcode_reasons?.length ? ` (${s.transcode_reasons.map(humanize).join(', ')})` : ''}
					{#if s.bitrate}· {formatBitrate(s.bitrate)}{/if}
					{#if s.state && s.state !== 'playing'}· {humanize(s.state)}{/if}
					{#if s.started_at}· started {formatDateTime(s.started_at)}{/if}
					{#if targetIds.has(`${s.server_id}:${s.session_id}`)}<span class="badge ml-1 text-warn">Target</span>{/if}
				</li>
			{/each}
		</ul>
	</details>
{/if}
