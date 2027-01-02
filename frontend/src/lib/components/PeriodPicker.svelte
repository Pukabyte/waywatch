<script lang="ts">
	// Choose a period: calendar periods at one press, a calendar, or typed dates.
	import { untrack } from 'svelte';
	import { calendarPeriods, toDateInput } from '../stats.ts';
	import RangeCalendar from './RangeCalendar.svelte';

	interface Props {
		id: string;
		/** First and last day to start from, "YYYY-MM-DD" or ''. */
		from: string;
		to: string;
		/** Either end may stay empty. */
		open?: boolean;
		/** Says what is wrong with typed or picked dates; '' when nothing is. */
		check: (from: string, to: string) => string;
		onapply: (from: string, to: string) => void;
		oncancel: () => void;
	}
	let { id, from, to, open = false, check, onapply, oncancel }: Props = $props();

	let first = $state(untrack(() => from));
	let last = $state(untrack(() => to));
	let error = $state('');
	const today = toDateInput(Date.now());
	/** What opened this; gets the focus back, as the panel closes under it. */
	const opener = document.activeElement as HTMLElement | null;

	function done(a: string, b: string) {
		opener?.focus();
		onapply(a, b);
	}
	function onsubmit(e: SubmitEvent) {
		e.preventDefault();
		error = check(first, last);
		if (!error) done(first, last);
	}
</script>

<form {id} class="card card-pad ml-auto flex w-fit max-w-full flex-col gap-4" {onsubmit} novalidate>
	<div class="flex flex-wrap gap-x-6 gap-y-3">
		<div class="-ml-2 flex flex-wrap content-start gap-1 md:w-28 md:flex-col" role="group" aria-label="Calendar periods">
			{#if open}
				<button type="button" class="btn btn-ghost btn-sm justify-start text-sm" onclick={() => done('', '')}>Any time</button>
			{/if}
			{#each calendarPeriods() as p (p.label)}
				<button type="button" class="btn btn-ghost btn-sm justify-start text-sm" onclick={() => done(p.from, p.to)}>{p.label}</button>
			{/each}
		</div>
		<RangeCalendar bind:from={first} bind:to={last} max={today} />
	</div>
	<div class="flex flex-wrap items-end gap-3">
		<div>
			<label class="label" for="{id}-from">From{open ? ' (optional)' : ''}</label>
			<input id="{id}-from" type="date" class="input w-auto" bind:value={first} max={today} aria-invalid={error ? 'true' : undefined} aria-describedby="{id}-err" />
		</div>
		<div>
			<label class="label" for="{id}-to">To ({open ? 'optional' : 'inclusive'})</label>
			<input id="{id}-to" type="date" class="input w-auto" bind:value={last} aria-invalid={error ? 'true' : undefined} aria-describedby="{id}-err" />
		</div>
		<button type="submit" class="btn btn-primary">Apply</button>
		<button type="button" class="btn btn-ghost" onclick={() => (opener?.focus(), oncancel())}>Cancel</button>
	</div>
	<p id="{id}-err" class="text-xs text-bad empty:hidden" role="alert">{error}</p>
</form>
