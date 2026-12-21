<script lang="ts">
	// A titled chart with a measurement note, loading/empty/error states and
	// an accessible data-table alternative.
	import type { Snippet } from 'svelte';
	import type { ECOption } from '../echarts.ts';
	import Chart from './Chart.svelte';
	import ErrorState from './ErrorState.svelte';
	import Icon from './Icon.svelte';

	interface Props {
		title: string;
		/** "How this is measured". */
		note?: string;
		option: ECOption | null;
		label: string;
		height?: number;
		loading?: boolean;
		error?: unknown;
		empty?: boolean;
		emptyText?: string;
		table?: { columns: string[]; rows: (string | number)[][] } | null;
		onretry?: () => void;
		class?: string;
		actions?: Snippet;
	}
	let {
		title,
		note,
		option,
		label,
		height = 240,
		loading = false,
		error = null,
		empty = false,
		emptyText = 'No plays in this period.',
		table = null,
		onretry,
		class: cls = '',
		actions
	}: Props = $props();

	let showTable = $state(false);
	const id = `cc-${Math.random().toString(36).slice(2, 8)}`;
</script>


<section class="card flex min-w-0 flex-col overflow-hidden {cls}" aria-labelledby="{id}-t">
	<header class="flex items-start gap-3 border-b border-line px-pad py-3">
		<div class="min-w-0 flex-1">
			<h2 id="{id}-t" class="text-sm font-semibold text-fg">{title}</h2>
			{#if note}<p class="mt-1 text-xs leading-5 text-subtle">{note}</p>{/if}
		</div>
		<div class="flex shrink-0 flex-wrap items-center justify-end gap-1.5">
			{@render actions?.()}
			{#if table && !error && !empty}
				<button
					type="button"
					class="btn btn-ghost btn-sm"
					aria-pressed={showTable}
					onclick={() => (showTable = !showTable)}
				>
					<Icon name={showTable ? 'chart' : 'table'} size={14} />
					{showTable ? 'Chart' : 'Table'}
				</button>
			{/if}
		</div>
	</header>
	<div class="min-w-0 flex-1 p-pad">
		{#if error}
			<ErrorState {error} what="this chart" {onretry} />
		{:else if loading && !option}
			<div class="skeleton w-full" style="height: {height}px"></div>
		{:else if empty || !option}
			<div class="grid place-items-center text-sm text-subtle" style="height: {Math.min(height, 160)}px">
				{emptyText}
			</div>
		{:else if showTable && table}
			<div class="overflow-auto" style="max-height: {Math.max(height, 240)}px">
				<table class="table">
					<caption class="sr-only">{title}</caption>
					<thead>
						<tr>{#each table.columns as c, i (i)}<th scope="col" class={i > 0 ? 'text-right' : ''}>{c}</th>{/each}</tr>
					</thead>
					<tbody>
						{#each table.rows as r, i (i)}
							<tr>
								{#each r as cell, j (j)}
									{#if j === 0}<th scope="row" class="font-normal text-fg">{cell}</th>{:else}<td class="num text-right">{cell}</td>{/if}
								{/each}
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{:else}
			<div class={loading ? 'opacity-60 transition-opacity' : ''}>
				<Chart {option} {height} {label} />
			</div>
		{/if}
	</div>
</section>
