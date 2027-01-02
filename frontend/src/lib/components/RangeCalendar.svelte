<script lang="ts">
	// Two months side by side to pick a range of days: the first press starts it,
	// the second ends it. Ported from BoardUI's date range picker (MIT).
	import { tick, untrack } from 'svelte';
	import { MediaQuery } from 'svelte/reactivity';
	import { addDays, addMonths, DAYS, fromDateInput, monthDays, monthIndex } from '../stats.ts';
	import Icon from './Icon.svelte';

	interface Props {
		/** First and last day, "YYYY-MM-DD"; one that is empty leaves that end open. */
		from: string;
		to: string;
		/** Last day that can be picked. */
		max: string;
	}
	let { from = $bindable(), to = $bindable(), max }: Props = $props();

	let root: HTMLDivElement | undefined = $state();
	/** The day pressed first, while the second is awaited. */
	let start = $state<string | null>(null);
	/** The day under the pointer or the focus, to preview the range. */
	let over = $state('');
	/** The one day Tab reaches; arrow keys move it. */
	let cursor = $state(untrack(() => (fromDateInput(to) === null ? max : to)));
	/** Month on the right; the one before it is on the left where there is room. */
	let view = $state(untrack(() => monthIndex(cursor)));
	const wide = new MediaQuery('min-width: 40rem');

	function reveal(day: string) {
		const m = monthIndex(day);
		if (m !== view && !(wide.current && m === view - 1)) view = m;
	}

	// Typed dates and shortcuts from outside bring their month into view.
	$effect(() => {
		if (start !== null && (from !== start || to !== start)) start = null;
		const day = to || from;
		if (fromDateInput(day) === null || day > max) return;
		cursor = day;
		untrack(() => reveal(day));
	});

	const range = $derived(start === null ? [from || (to && '0000'), to || (from && max)] : [start, over || start].sort());
	const atEnd = $derived(view >= monthIndex(max));

	function pick(day: string) {
		if (start === null) {
			start = over = from = to = day;
			return;
		}
		[from, to] = [start, day].sort();
		start = null;
	}

	function turn(by: number) {
		view += by;
		const moved = addMonths(cursor, by);
		cursor = moved > max ? max : moved;
	}

	async function onkeydown(e: KeyboardEvent) {
		const day = (e.target as HTMLElement).dataset.day;
		if (!day) return;
		const weekday = (new Date(fromDateInput(day)!).getDay() + 6) % 7;
		const moves: Record<string, () => string> = {
			ArrowLeft: () => addDays(day, -1),
			ArrowRight: () => addDays(day, 1),
			ArrowUp: () => addDays(day, -7),
			ArrowDown: () => addDays(day, 7),
			Home: () => addDays(day, -weekday),
			End: () => addDays(day, 6 - weekday),
			PageUp: () => addMonths(day, -1),
			PageDown: () => addMonths(day, 1)
		};
		const next = moves[e.key]?.();
		if (!next) return;
		e.preventDefault();
		cursor = next > max ? max : next;
		reveal(cursor);
		await tick();
		root?.querySelector<HTMLElement>(`[data-day="${cursor}"]`)?.focus();
	}

	const title = (m: number) => new Date(0, m).toLocaleDateString(undefined, { month: 'long', year: 'numeric' });
	const fullDate = (day: string) => new Date(fromDateInput(day)!).toLocaleDateString(undefined, { dateStyle: 'full' });
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -- keys only move the focus between the day buttons inside -->
<div bind:this={root} class="relative flex w-fit gap-8" {onkeydown} onpointerleave={() => (over = start ?? '')}>
	<button type="button" class="btn btn-ghost btn-sm btn-icon absolute top-0 left-0" onclick={() => turn(-1)}>
		<Icon name="chevron-left" size={16} /><span class="sr-only">Previous month</span>
	</button>
	<button type="button" class="btn btn-ghost btn-sm btn-icon absolute top-0 right-0" disabled={atEnd} onclick={() => turn(1)}>
		<Icon name="chevron-right" size={16} /><span class="sr-only">Next month</span>
	</button>
	{#each wide.current ? [view - 1, view] : [view] as m (m)}
		<table class="border-collapse">
			<caption class="h-7 pt-1 text-sm font-medium text-fg" aria-live="polite">{title(m)}</caption>
			<thead>
				<tr>
					{#each DAYS as d (d)}
						<th scope="col" class="h-9 text-xs font-medium text-subtle"><span aria-hidden="true">{d.slice(0, 2)}</span><span class="sr-only">{d}</span></th>
					{/each}
				</tr>
			</thead>
			<tbody>
				{#each monthDays(m) as week, w (w)}
					<tr>
						{#each week as day, i (i)}
							{@const inside = !!day && !!range[0] && day >= range[0] && day <= range[1]}
							{@const first = day === range[0]}
							{@const last = day === range[1]}
							<td class="relative p-0 pb-1">
								{#if day}
									{#if inside && !(first && last)}
										<span
											aria-hidden="true"
											class="absolute top-0 bottom-1 bg-accent-soft {first ? 'left-1/2' : 'left-0'} {last ? 'right-1/2' : 'right-0'} {i === 0 ? 'rounded-l-lg' : ''} {i === 6 ? 'rounded-r-lg' : ''}"
										></span>
									{/if}
									<button
										type="button"
										data-day={day}
										tabindex={day === cursor ? 0 : -1}
										disabled={day > max}
										aria-pressed={inside}
										aria-label={fullDate(day)}
										aria-current={day === max ? 'date' : undefined}
										class="num relative block size-9 rounded-lg text-sm transition-colors disabled:text-subtle disabled:opacity-50 {first || last
											? 'bg-accent font-semibold text-accent-fg'
											: inside
												? 'text-fg'
												: 'text-fg enabled:hover:bg-hover'}"
										onclick={() => pick(day)}
										onpointerenter={() => (over = day)}
										onfocus={() => ((cursor = day), (over = day))}
									>
										{Number(day.slice(8))}
									</button>
								{/if}
							</td>
						{/each}
					</tr>
				{/each}
			</tbody>
		</table>
	{/each}
</div>
