<script lang="ts">
	import { methodLabel } from '../format.ts';

	let { method, class: cls = '' }: { method: string | null | undefined; class?: string } = $props();
	const colors: Record<string, string> = {
		direct_play: 'text-m-dp-text',
		direct_stream: 'text-m-ds-text',
		transcode: 'text-m-tc-text'
	};
	// Shape glyphs so the method is never conveyed by color alone.
	const glyph: Record<string, string> = {
		direct_play: 'M1 1h6v6H1z',
		direct_stream: 'M4 0.5 7.5 4 4 7.5 0.5 4z',
		transcode: 'M4 0.8 7.4 7H0.6z'
	};
</script>

<span class="badge {colors[method ?? ''] ?? 'text-muted'} {cls}">
	<svg width="8" height="8" viewBox="0 0 8 8" aria-hidden="true">
		<path d={glyph[method ?? ''] ?? 'M4 1a3 3 0 1 0 0 6 3 3 0 0 0 0-6z'} fill="currentColor" />
	</svg>
	{methodLabel(method)}
</span>
