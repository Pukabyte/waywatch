<script lang="ts">
	import { CONFIDENCE, TONE_TEXT } from '../../ops.ts';
	import type { Confidence } from '../../ops-types.ts';

	let { confidence }: { confidence: Confidence } = $props();
	const meta = $derived(CONFIDENCE[confidence] ?? CONFIDENCE.suspected);
</script>

<span class="badge {TONE_TEXT[meta.tone]}" title={meta.description}>
	{meta.label}<span class="sr-only">: {meta.description}</span>
</span>
