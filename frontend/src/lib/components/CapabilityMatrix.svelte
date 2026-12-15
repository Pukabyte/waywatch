<script lang="ts">
	import { CAPABILITY_LABELS, CAPABILITY_ORDER, SUPPORT_LABELS, isAvailable } from '../capabilities.ts';
	import type { Capabilities, Support } from '../types.ts';

	let { capabilities, caption = 'Detected capabilities' }: { capabilities: Capabilities; caption?: string } =
		$props();

	const tone: Record<Support, string> = {
		native: 'text-ok',
		plugin: 'text-ok',
		plugin_missing: 'text-warn',
		agent: 'text-info',
		unavailable: 'text-subtle',
		unknown: 'text-subtle'
	};
	const rows = $derived(
		CAPABILITY_ORDER.map((c) => ({
			key: c,
			label: CAPABILITY_LABELS[c],
			support: (capabilities?.[c]?.support ?? 'unknown') as Support,
			note: capabilities?.[c]?.note ?? ''
		}))
	);
	const available = $derived(rows.filter((r) => isAvailable(r.support)).length);
</script>

<div class="overflow-hidden rounded-md border border-line">
	<table class="table">
		<caption class="border-b border-line bg-raised px-3 py-2 text-left text-xs text-muted">
			{caption} · <span class="num">{available}</span> of {rows.length} available
		</caption>
		<thead class="sr-only">
			<tr><th scope="col">Capability</th><th scope="col">Support</th><th scope="col">Note</th></tr>
		</thead>
		<tbody>
			{#each rows as r (r.key)}
				<tr>
					<th scope="row" class="py-1.5! text-sm! font-normal! text-fg!">{r.label}</th>
					<td class="py-1.5! whitespace-nowrap">
						<span class="inline-flex items-center gap-1.5 text-xs font-medium {tone[r.support]}">
							<svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
								{#if isAvailable(r.support)}
									<path d="m1.5 5.2 2.3 2.3L8.5 2.5" stroke="currentColor" stroke-width="1.8" fill="none" stroke-linecap="round" stroke-linejoin="round" />
								{:else if r.support === 'plugin_missing' || r.support === 'agent'}
									<circle cx="5" cy="5" r="3.5" stroke="currentColor" stroke-width="1.6" fill="none" />
								{:else}
									<path d="M2 5h6" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" />
								{/if}
							</svg>
							{SUPPORT_LABELS[r.support]}
						</span>
					</td>
					<td class="py-1.5! text-xs text-muted">{r.note}</td>
				</tr>
			{/each}
		</tbody>
	</table>
</div>
