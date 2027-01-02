<script lang="ts">
	// A figure whose changed digits cross-fade in place: upwards when it grew,
	// downwards when it shrank. Plain text except while it moves, so it reads,
	// copies and is found like any text.
	import { untrack } from 'svelte';

	let { value }: { value: string } = $props();

	let last = untrack(() => value);
	let old = $state<string | null>(null);
	$effect.pre(() => {
		if (value === last) return;
		old = last;
		last = value;
	});

	const amount = (s: string) => Number(s.replace(/[^\d.]/g, ''));
	const dir = $derived(old !== null && amount(value) < amount(old) ? -1 : 1);
</script>

{#if old === null}{value}{:else}{#key value}<span class="changing" style="--dir: {dir}" onanimationend={() => (old = null)}
			>{#each value as ch, i (i)}{@const was = old.length === value.length ? old[i] : ''}{#if ch === was}{ch}{:else}<span class="slot"
						>{#if was}<span class="old" aria-hidden="true">{was}</span>{/if}<span class="new">{ch}</span></span
					>{/if}{/each}</span
		>{/key}{/if}

<style>
	/* Transitions.dev — Number subtle change */
	.changing {
		white-space: pre;
	}
	.slot {
		position: relative;
		display: inline-block;
	}
	.new {
		display: inline-block;
		animation: number-in 455ms cubic-bezier(0.22, 1, 0.36, 1) both;
	}
	.old {
		position: absolute;
		inset: 0;
		text-align: center;
		pointer-events: none;
		animation: number-out 455ms cubic-bezier(0.22, 1, 0.36, 1) both;
	}
	@keyframes number-in {
		from {
			transform: translateY(calc(0.14em * var(--dir)));
			opacity: 0;
			filter: blur(0.042em);
		}
	}
	@keyframes number-out {
		to {
			transform: translateY(calc(-0.14em * var(--dir)));
			opacity: 0;
			filter: blur(0.042em);
		}
	}
</style>
