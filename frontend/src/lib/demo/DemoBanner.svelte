<script lang="ts">
	// Persistent notice shown on every page of the static demo build.
	const REPO = 'https://github.com/TaakoOfficial/waywatch';
</script>

<div
	class="pointer-events-none fixed bottom-3 left-3 z-40 max-w-[calc(100vw-1.5rem)]"
	role="note"
	aria-label="Demo notice"
>
	<p class="pointer-events-auto rounded-md border border-line bg-raised px-3 py-1.5 text-xs text-muted shadow-[var(--ww-shadow)]">
		Demo with sample data — not connected to any server.
		<a class="link whitespace-nowrap" href={REPO} target="_blank" rel="noopener noreferrer">View on GitHub</a>
	</p>
</div>
