<script lang="ts">
	// Picks a widget to add. Only widgets the viewer may see are offered; the
	// same widget can be added more than once (with different settings).
	import { can } from '../../session.svelte.ts';
	import { WIDGET_TYPES, type WidgetType } from '../../dashboard/layout.ts';
	import { GROUP_LABELS, permitted, WIDGETS, type WidgetGroup } from '../../dashboard/widgets.ts';
	import Dialog from '../Dialog.svelte';
	import Icon from '../Icon.svelte';

	interface Props {
		open: boolean;
		/** Widget types already on the dashboard (marked, still addable). */
		placed: Set<WidgetType>;
		full: boolean;
		onadd: (type: WidgetType) => void;
		onclose?: () => void;
	}
	let { open = $bindable(), placed, full, onadd, onclose }: Props = $props();

	const groups = $derived(
		(Object.keys(GROUP_LABELS) as WidgetGroup[])
			.map((g) => ({ g, types: WIDGET_TYPES.filter((t) => WIDGETS[t].group === g && permitted(t, can)) }))
			.filter((x) => x.types.length)
	);
</script>

<Dialog bind:open title="Add a widget" description="Widgets show data from the pages you have access to." size="lg" {onclose}>
	{#if full}
		<p class="mb-3 text-sm text-warn" role="status">The overview is full. Remove a widget before adding another.</p>
	{/if}
	<div class="space-y-5">
		{#each groups as { g, types } (g)}
			<section aria-labelledby="add-{g}">
				<h3 id="add-{g}" class="eyebrow mb-2">{GROUP_LABELS[g]}</h3>
				<ul class="grid gap-2 sm:grid-cols-2">
					{#each types as t (t)}
						<li class="flex items-start gap-3 rounded-md border border-line p-3">
							<div class="min-w-0 flex-1">
								<p class="text-sm font-medium text-fg">
									{WIDGETS[t].title}
									{#if placed.has(t)}<span class="badge ml-1 text-subtle">On the overview</span>{/if}
								</p>
								<p class="mt-0.5 text-xs text-muted">{WIDGETS[t].description}</p>
							</div>
							<button type="button" class="btn btn-sm shrink-0" disabled={full} onclick={() => onadd(t)} aria-label="Add {WIDGETS[t].title}">
								<Icon name="plus" size={14} /> Add
							</button>
						</li>
					{/each}
				</ul>
			</section>
		{/each}
	</div>
	{#snippet footer()}
		<button type="button" class="btn" onclick={() => (open = false)}>Close</button>
	{/snippet}
</Dialog>
