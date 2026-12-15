<script lang="ts">
	// ECharts host. The library loads on first use (separate chunk).
	import { onDestroy, onMount } from 'svelte';
	import type { ECOption } from '../echarts.ts';

	interface Props {
		option: ECOption;
		height?: number;
		/** Accessible summary of what the chart shows. */
		label: string;
	}
	let { option, height = 240, label }: Props = $props();

	let el: HTMLDivElement | undefined = $state();
	let chart: { setOption: (o: ECOption, opts?: object) => void; resize: () => void; dispose: () => void } | null =
		$state(null);
	let ro: ResizeObserver | null = null;

	onMount(() => {
		let cancelled = false;
		void import('../echarts.ts').then(({ echarts }) => {
			if (cancelled || !el) return;
			const c = echarts.init(el, null, { renderer: 'svg' });
			chart = c;
			ro = new ResizeObserver(() => c.resize());
			ro.observe(el);
		});
		return () => {
			cancelled = true;
		};
	});

	$effect(() => {
		const o = option;
		chart?.setOption(o, { notMerge: true, lazyUpdate: true });
	});

	onDestroy(() => {
		ro?.disconnect();
		chart?.dispose();
	});
</script>

<div bind:this={el} role="img" aria-label={label} style="height: {height}px" class="w-full"></div>
