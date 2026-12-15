<script lang="ts">
	// One bar per UTC day. Days without data are grey, never green.
	import { formatUptime, TONE_BG, uptimeTone } from '../../ops.ts';

	interface Day {
		day: string;
		uptime_pct: number | null;
		maintenance?: boolean;
		maintenance_ms?: number;
	}
	let { days, label }: { days: Day[]; label: string } = $props();

	function title(d: Day): string {
		const maint = d.maintenance || (d.maintenance_ms ?? 0) > 0;
		return `${d.day}: ${formatUptime(d.uptime_pct)}${maint ? ' (includes maintenance)' : ''}`;
	}
</script>

<div>
	<ol class="flex h-8 items-stretch gap-px" aria-label={label}>
		{#each days as d (d.day)}
			<li class="min-w-0 flex-1 rounded-[2px] {TONE_BG[uptimeTone(d.uptime_pct)]}" title={title(d)}>
				<span class="sr-only">{title(d)}</span>
			</li>
		{/each}
	</ol>
	{#if days.length > 1}
		<div class="mt-1 flex justify-between text-[0.6875rem] text-subtle">
			<span>{days.length} days ago</span>
			<span>Today (UTC)</span>
		</div>
	{/if}
</div>
